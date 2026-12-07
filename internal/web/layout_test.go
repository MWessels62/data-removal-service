package web

import (
	"strings"
	"testing"
)

// The nav-link rule (display: inline-flex) outranks .hidden, so without its own
// override the job pill is visible on every page even when nothing is sending.
func TestJobPillStaysHiddenWithoutAJob(t *testing.T) {
	body := dashboard(t, smokeServer(t))
	if !strings.Contains(body, `id="global-job-indicator" href="/brokers" class="hidden`) {
		t.Fatal("job indicator should render hidden")
	}
	css, err := staticFS.ReadFile("static/css/app.css")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(css), ".site-nav-inner a.hidden { display: none; }") {
		t.Error("the hidden override for nav links is missing: the pill would show with no job running")
	}
}

// dashboard renders the Dashboard page and returns its HTML.
func dashboard(t *testing.T, s *Server) string {
	t.Helper()
	rec := checkGET(s, "/")
	if rec.Code != 200 {
		t.Fatalf("dashboard: %d", rec.Code)
	}
	return rec.Body.String()
}
