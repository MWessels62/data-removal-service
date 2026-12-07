package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
)

func browserGET(s *Server, target, host string) *httptest.ResponseRecorder {
	req := loopbackRequest(http.MethodGet, target, nil)
	if host != "" {
		req.Host = host
	}
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec := httptest.NewRecorder()
	s.setupRouter().ServeHTTP(rec, req)
	return rec
}

func TestScriptPolicyUsesANonce(t *testing.T) {
	s := smokeServer(t)
	rec := browserGET(s, "/", "")
	csp := rec.Header().Get("Content-Security-Policy")
	m := regexp.MustCompile(`script-src 'self' 'nonce-([A-Za-z0-9_-]+)';`).FindStringSubmatch(csp)
	if m == nil || strings.Contains(strings.SplitN(strings.SplitN(csp, "script-src", 2)[1], ";", 2)[0], "unsafe-inline") {
		t.Fatalf("script-src = %q", csp)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<script>") {
		t.Error("an inline script has no nonce")
	}
	if !strings.Contains(body, `<script nonce="`+m[1]+`">`) || !strings.Contains(body, `"inlineScriptNonce":"`+m[1]+`"`) {
		t.Error("page scripts or htmx config don't carry this response's nonce")
	}
	if again := browserGET(s, "/", "").Header().Get("Content-Security-Policy"); again == csp {
		t.Error("the nonce is the same on two responses")
	}
	// Inline handlers would be refused now: none may be left in any page.
	for _, page := range []string{"/", "/brokers", "/pipeline", "/history", "/settings", "/tasks", "/brokers/spokeo/email"} {
		if b := browserGET(s, page, "").Body.String(); regexp.MustCompile(`\son(click|change|keydown|submit|input|load)=`).MatchString(b) {
			t.Errorf("%s still has an inline event handler", page)
		}
	}
}

func TestErrorPages(t *testing.T) {
	s := smokeServer(t)
	rec := browserGET(s, "/pipeline/responses/99999", "")
	body := rec.Body.String()
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") ||
		!strings.Contains(body, "That page isn’t here") || !strings.Contains(body, "Response not found.") || !strings.Contains(body, `href="/pipeline"`) {
		t.Fatalf("404 page: %d %q\n%s", rec.Code, rec.Header().Get("Content-Type"), body)
	}
	if rec := browserGET(s, "/no/such/page", ""); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "That page isn’t here") {
		t.Errorf("unknown route: %d", rec.Code)
	}
	// htmx and API callers keep the plain message.
	req := loopbackRequest(http.MethodGet, "/pipeline/responses/99999", nil)
	req.Header.Set("Accept", "text/html")
	req.Header.Set("HX-Request", "true")
	plain := httptest.NewRecorder()
	s.setupRouter().ServeHTTP(plain, req)
	if strings.TrimSpace(plain.Body.String()) != "Response not found" {
		t.Errorf("htmx error = %q", plain.Body.String())
	}
	// A page served for a foreign Host (DNS rebinding) never gets the
	// layout, which names the profiles.
	if rec := browserGET(s, "/no/such/page", "attacker.example"); rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "<nav") {
		t.Errorf("foreign host got %d with the layout", rec.Code)
	}
}

func TestHistoryNamesAndLabels(t *testing.T) {
	s := smokeServer(t)
	for _, rec := range []history.Record{
		{ProfileID: "default", BrokerID: "spokeo", BrokerName: "spokeo", Email: "privacy@spokeo.com", Template: "gdpr", Status: history.StatusSent, SentAt: time.Now()},
		{ProfileID: "default", BrokerID: "spokeo", BrokerName: "Spokeo", Email: "privacy@spokeo.com", Template: "access-popia", Status: history.StatusFailed, SentAt: time.Now()},
	} {
		r := rec
		if err := s.historyStore.Add(&r); err != nil {
			t.Fatal(err)
		}
	}
	page := checkGET(s, "/history").Body.String()
	for _, want := range []string{`<h2 class="font-medium text-primary">Spokeo</h2>`, "GDPR erasure letter", "POPIA check letter", "Sent without an error", "not data removed", ">50%<"} {
		if !strings.Contains(page, want) {
			t.Errorf("history page is missing %q", want)
		}
	}
	if strings.Contains(page, `text-primary">spokeo</h2>`) || strings.Contains(page, "gdpr template") || strings.Contains(page, "Success Rate") {
		t.Error("history still shows ids, template names or the old rate")
	}
	// Filtering to failed keeps the totals for all of them.
	if f := checkGET(s, "/history?status=failed").Body.String(); !strings.Contains(f, ">50%<") {
		t.Error("totals changed with the filter")
	}
}
