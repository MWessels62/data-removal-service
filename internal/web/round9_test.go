package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/inbox"
)

// hxRequest sends a request as htmx would, with optional HX-Target and form.
func hxRequest(t *testing.T, s *Server, method, target, hxTarget string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req := loopbackRequest(method, target, body)
	req.Header.Set("HX-Request", "true")
	if hxTarget != "" {
		req.Header.Set("HX-Target", hxTarget)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	rec := httptest.NewRecorder()
	s.setupRouter().ServeHTTP(rec, req)
	return rec
}

func addReply(t *testing.T, s *Server, typ, subject, body string, review bool) *history.BrokerResponse {
	t.Helper()
	r := &history.BrokerResponse{ProfileID: "default", BrokerID: "spokeo", BrokerName: "Spokeo", ResponseType: typ,
		EmailSubject: subject, EmailBody: body, NeedsReview: review, ReceivedAt: time.Now().Add(-time.Hour)}
	if err := s.historyStore.AddBrokerResponse(r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestMarkSpansEscapesAndCuts(t *testing.T) {
	text := `<b>Hi</b> we have removed your data & more text after it`
	sp := []inbox.Span{{Start: 13, End: 35}}
	got := string(markSpans(text, sp, 0))
	want := `&lt;b&gt;Hi&lt;/b&gt; we <mark class="why-mark">have removed your data</mark> &amp; more text after it`
	if got != want {
		t.Errorf("markSpans =\n%s\nwant\n%s", got, want)
	}
	cut := string(markSpans(text, sp, 20))
	if !strings.HasSuffix(cut, "…") || strings.Count(cut, "<mark") != 1 || strings.Contains(cut, "more text") {
		t.Errorf("cut = %s", cut)
	}
}

func TestReplyPageShowsWhy(t *testing.T) {
	s := smokeServer(t)
	r := addReply(t, s, "no_data_held", "Your request", "Hello. We were unable to find a record associated with this email address. Thanks", true)
	page := checkGET(s, fmt.Sprintf("/pipeline/responses/%d", r.ID)).Body.String()
	for _, want := range []string{"Why it was read this way", `<mark class="why-mark">unable to find a record associated with this email</mark>`, "&ldquo;unable to find a record"} {
		if !strings.Contains(page, want) {
			t.Errorf("reply page is missing %q", want)
		}
	}
	// Unknown replies say why nothing is highlighted.
	u := addReply(t, s, "unknown", "Hi", "Please see attached.", true)
	if page := checkGET(s, fmt.Sprintf("/pipeline/responses/%d", u.ID)).Body.String(); !strings.Contains(page, "Nothing in it matched a reply we know") {
		t.Error("unknown reply has no explanation")
	}
}

func TestReviewDecisionInPlace(t *testing.T) {
	s := smokeServer(t)
	if err := s.historyStore.Add(&history.Record{ProfileID: "default", BrokerID: "spokeo", BrokerName: "Spokeo", Email: "e", Template: "gdpr", Status: history.StatusSent, SentAt: time.Now().Add(-48 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	r := addReply(t, s, "success", "Opt-out completed", "We have removed your data.", true)
	// From the reply's own page: back to the full Action Required list,
	// with the confirmation carried over as a flash.
	rec := hxRequest(t, s, http.MethodPost, fmt.Sprintf("/api/pipeline/responses/%d/accept", r.ID), "review-decision", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("HX-Redirect") != "/pipeline?view=actions" {
		t.Fatalf("accept from reply page: %d redirect=%q", rec.Code, rec.Header().Get("HX-Redirect"))
	}
	if c := rec.Result().Cookies(); len(c) != 1 || c[0].Name != flashCookie || !strings.Contains(c[0].Value, "Accepted:%20Spokeo") {
		t.Errorf("accept flash = %+v", c)
	}

	r2 := addReply(t, s, "unknown", "Hi", "Hello", true)
	rec = hxRequest(t, s, http.MethodPost, fmt.Sprintf("/api/pipeline/responses/%d/reviewed", r2.ID), "review-decision", nil)
	if rec.Header().Get("HX-Redirect") != "/pipeline?view=actions" {
		t.Errorf("reviewed from reply page: redirect=%q", rec.Header().Get("HX-Redirect"))
	}
	// Without JavaScript, a plain redirect.
	r4 := addReply(t, s, "unknown", "Hi there", "Hello", true)
	rec = httptest.NewRecorder()
	s.setupRouter().ServeHTTP(rec, loopbackRequest(http.MethodPost, fmt.Sprintf("/api/pipeline/responses/%d/reviewed", r4.ID), strings.NewReader("")))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/pipeline?view=actions" {
		t.Errorf("reviewed without htmx: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// From the task list (no target) the row just goes.
	r3 := addReply(t, s, "unknown", "Hi again", "Hello", true)
	rec = hxRequest(t, s, http.MethodPost, fmt.Sprintf("/api/pipeline/responses/%d/reviewed", r3.ID), "", nil)
	if tr, after := rec.Header().Get("HX-Trigger"), rec.Header().Get("HX-Trigger-After-Settle"); rec.Body.Len() != 0 || !strings.Contains(tr, "toast") || !strings.Contains(after, "pipeline-changed") {
		t.Errorf("reviewed from list: %q %q %q", rec.Body.String(), tr, after)
	}
}

func TestSearchRecordInPlace(t *testing.T) {
	s, _ := searchServer(t)
	rec := hxRequest(t, s, http.MethodPost, "/api/search/peeps", "site-peeps", url.Values{"result": {"not_found"}})
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.HasPrefix(strings.TrimSpace(body), `<article class="search-row" id="site-peeps"`) ||
		!strings.Contains(body, "Not found <time") || !strings.Contains(body, "Recorded.") ||
		!strings.Contains(body, `id="search-count" class="text-sm text-secondary" hx-swap-oob="true">1 of 2 sites searched.`) {
		t.Fatalf("record in place: %d %s", rec.Code, body)
	}
	if !strings.Contains(rec.Header().Get("HX-Trigger"), "Recorded: Peeps, not found") {
		t.Errorf("toast = %q", rec.Header().Get("HX-Trigger"))
	}
	// An error stays in the card too, with a 200 so htmx swaps it in.
	rec = hxRequest(t, s, http.MethodPost, "/api/search/peeps", "site-peeps", url.Values{})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "alert-error") {
		t.Errorf("error in place: %d %s", rec.Code, rec.Body.String())
	}
	page := checkGET(s, "/pipeline/search").Body.String()
	if !strings.Contains(page, "1 of 2 sites searched.") {
		t.Error("page has no searched count")
	}
}

func TestTimelineExpandsReplies(t *testing.T) {
	s := smokeServer(t)
	if err := s.historyStore.Add(&history.Record{ProfileID: "default", BrokerID: "spokeo", BrokerName: "Spokeo", Email: "e", Template: "gdpr", Status: history.StatusSent, SentAt: time.Now().Add(-48 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	addReply(t, s, "success", "Done", "Hello. We have removed your data from our site.", false)
	page := checkGET(s, "/brokers/spokeo/timeline").Body.String()
	for _, want := range []string{`<details class="reply-details`, "Read the reply", `<mark class="why-mark">We have removed</mark>`, "Open its page"} {
		if !strings.Contains(page, want) {
			t.Errorf("timeline is missing %q", want)
		}
	}
}

func TestNotificationsSinceAndPrivacy(t *testing.T) {
	s := smokeServer(t)
	get := func(since int64) (out struct {
		Now   int64       `json:"now"`
		Items []replyNote `json:"items"`
	}) {
		rec := checkGET(s, fmt.Sprintf("/api/notifications?since=%d", since))
		if rec.Code != http.StatusOK {
			t.Fatalf("notifications: %d", rec.Code)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("json: %v %s", err, rec.Body.String())
		}
		return out
	}
	first := get(0)
	if len(first.Items) != 0 || first.Now == 0 {
		t.Fatalf("baseline call = %+v", first)
	}
	addReply(t, s, "identity_required", "ID please", "Send a copy of your ID", true)
	got := get(first.Now - 1)
	if len(got.Items) != 1 || got.Items[0].Title != "Spokeo replied" || !strings.Contains(got.Items[0].Body, "needs your review") {
		t.Fatalf("new reply = %+v", got.Items)
	}
	if later := get(got.Now + 1); len(later.Items) != 0 {
		t.Errorf("seen reply reported again: %+v", later.Items)
	}

	// Polling doesn't count as using the page.
	s.lastActivity.Store(1)
	get(0)
	if s.lastActivity.Load() != 1 {
		t.Error("a notification poll counted as activity")
	}
}

func TestReplyHTMLShownAsReadableText(t *testing.T) {
	s := smokeServer(t)
	pixel := "https://tracker.example/open?m=" + strings.Repeat("A", 400)
	body := `<p>We processed your request to delete data associated with email address &quot;someone@example.com&quot;.</p>` +
		`<p>We were unable to find a record associated with this email so there was no information to delete.</p>` +
		`<img src="` + pixel + `" width="1" height="1" alt="" />`
	r := addReply(t, s, "no_data_held", "Your request", body, true)
	page := checkGET(s, fmt.Sprintf("/pipeline/responses/%d", r.ID)).Body.String()
	for _, bad := range []string{"&lt;p&gt;", "<p>We processed", "tracker.example", "&lt;img"} {
		if strings.Contains(page, bad) {
			t.Errorf("reply page shows %q", bad)
		}
	}
	for _, want := range []string{"example.com&#34;.\n\nWe were", `<mark class="why-mark">unable to find a record associated with this email</mark>`, "&#34;someone@example.com&#34;"} {
		if !strings.Contains(page, want) {
			t.Errorf("reply page is missing %q", want)
		}
	}
}

func TestReplyPageSenderAndLinkChecks(t *testing.T) {
	s := smokeServer(t)
	r := &history.BrokerResponse{ProfileID: "default", BrokerID: "spokeo", BrokerName: "Spokeo", ResponseType: "confirmation_required",
		EmailFrom: "privacy@spokeo.com", EmailSubject: "Confirm", EmailBody: "Please confirm your request.", NeedsReview: true,
		ConfirmURL: "https://evil.test/confirm?r=spokeo.com", FormURL: "https://www.spokeo.com/optout", SenderAuth: "fail", ReceivedAt: time.Now()}
	if err := s.historyStore.AddBrokerResponse(r); err != nil {
		t.Fatal(err)
	}
	page := checkGET(s, fmt.Sprintf("/pipeline/responses/%d", r.ID)).Body.String()
	for _, want := range []string{"Sender not verified", "hasn&rsquo;t changed Spokeo&rsquo;s status", "Goes to <strong>evil.test</strong>, not Spokeo&rsquo;s own site",
		"Goes to <strong>www.spokeo.com</strong></p>"} {
		if !strings.Contains(page, want) {
			t.Errorf("reply page is missing %q", want)
		}
	}
	ok := &history.BrokerResponse{ProfileID: "default", BrokerID: "spokeo", BrokerName: "Spokeo", ResponseType: "success",
		EmailFrom: "privacy@spokeo.com", EmailSubject: "Done", EmailBody: "We have removed your data.", SenderAuth: "pass", ReceivedAt: time.Now()}
	if err := s.historyStore.AddBrokerResponse(ok); err != nil {
		t.Fatal(err)
	}
	page = checkGET(s, fmt.Sprintf("/pipeline/responses/%d", ok.ID)).Body.String()
	if !strings.Contains(page, "Sender verified") || strings.Contains(page, "Sender not verified") {
		t.Error("verified sender not shown as verified")
	}
}
