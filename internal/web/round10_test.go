package web

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/smtptest"
)

func TestActionRequiredAcceptsInTheList(t *testing.T) {
	s := smokeServer(t)
	if err := s.historyStore.Add(&history.Record{ProfileID: "default", BrokerID: "spokeo", BrokerName: "Spokeo", Email: "privacy@spokeo.com", Template: "gdpr", Status: history.StatusSent, SentAt: time.Now().Add(-72 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	ok := &history.BrokerResponse{ProfileID: "default", BrokerID: "spokeo", BrokerName: "Spokeo", ResponseType: "success", EmailFrom: "privacy@spokeo.com",
		EmailSubject: "Done", EmailBody: "We have removed your data.", NeedsReview: true, SenderAuth: "pass", ReceivedAt: time.Now()}
	forged := &history.BrokerResponse{ProfileID: "default", BrokerID: "spokeo", BrokerName: "Spokeo", ResponseType: "success", EmailFrom: "privacy@spokeo.com",
		EmailSubject: "Also done", EmailBody: "We have removed your data.", NeedsReview: true, SenderAuth: "fail", ReceivedAt: time.Now()}
	for _, r := range []*history.BrokerResponse{ok, forged} {
		if err := s.historyStore.AddBrokerResponse(r); err != nil {
			t.Fatal(err)
		}
	}
	page := checkGET(s, "/pipeline?view=actions").Body.String()
	if !strings.Contains(page, fmt.Sprintf(`hx-post="/api/pipeline/responses/%d/accept"`, ok.ID)) || !strings.Contains(page, "Accept: Confirmed") {
		t.Errorf("verified reply has no Accept button")
	}
	if strings.Contains(page, fmt.Sprintf(`/api/pipeline/responses/%d/accept"`, forged.ID)) || strings.Contains(page, fmt.Sprintf(`/api/pipeline/responses/%d/reviewed"`, forged.ID)) {
		t.Error("an unverified reply can be accepted without reading it")
	}
	if !strings.Contains(page, "Sender not verified") {
		t.Error("unverified reply isn't marked")
	}
	if strings.Count(page, `>Needs review</span>`) > strings.Count(page, `<article`) {
		t.Error("a row shows Needs review twice")
	}
	// Accepting from the list removes the row (empty body) and moves the broker.
	rec := hxRequest(t, s, http.MethodPost, fmt.Sprintf("/api/pipeline/responses/%d/accept", ok.ID), "", nil)
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 {
		t.Fatalf("accept from list: %d %q", rec.Code, rec.Body.String())
	}
	latest, _ := s.historyStore.LatestRequests("default")
	if len(latest) != 1 || latest[0].PipelineStatus != history.PipelineConfirmed {
		t.Errorf("after Accept: %+v", latest)
	}
}

func TestPipelineHeaderIsTidy(t *testing.T) {
	s := smokeServer(t)
	page := checkGET(s, "/pipeline").Body.String()
	if strings.Contains(page, "Configure Inbox") {
		t.Error("Configure Inbox button still shown beside the notice")
	}
	if !strings.Contains(page, "configure inbox monitoring in Settings") {
		t.Error("inbox notice missing")
	}
}

func TestWeeklySummary(t *testing.T) {
	relay := smtptest.Start(t)
	s := checkServer(t, relay, nil)
	now := time.Now()
	if err := s.historyStore.Add(&history.Record{ProfileID: "default", BrokerID: "za-one", BrokerName: "ZA One Bureau", Email: "io@za-one.example", Template: "gdpr", Status: history.StatusSent, SentAt: now.Add(-48 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.historyStore.AddBrokerResponse(&history.BrokerResponse{ProfileID: "default", BrokerID: "za-one", BrokerName: "ZA One Bureau", ResponseType: "unknown",
		EmailFrom: "io@za-one.example", EmailSubject: "Hi", EmailBody: "Please see attached.", NeedsReview: true, SenderAuth: "pass", ReceivedAt: now.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	p := s.activeProfile(loopbackRequest(http.MethodGet, "/", nil))
	sum := s.BuildSummary(p, now)
	for _, want := range []string{"1 reply needs your review", "This week: 1 reply arrived and 1 request was sent.", "Settings > Sending > Automation"} {
		if !strings.Contains(sum.Body, want) {
			t.Errorf("summary is missing %q:\n%s", want, sum.Body)
		}
	}
	if !strings.Contains(sum.Subject, "1 thing needs you") {
		t.Errorf("subject = %q", sum.Subject)
	}
	if strings.Contains(sum.Body, "ZA One") || strings.Contains(sum.Body, "za-one") || strings.Contains(sum.Body, p.FirstName) {
		t.Error("the summary names a broker or the person")
	}
	// The HTML version: the app's look, the same list, links into the app,
	// and still no names.
	for _, want := range []string{"1 thing needs you", "1 reply needs your review", `href="http://localhost:8080/pipeline?view=actions&amp;needs_review=true"`, "#5443db", "Settings &gt; Sending &gt; Automation"} {
		if !strings.Contains(sum.HTML, want) {
			t.Errorf("HTML summary is missing %q", want)
		}
	}
	if strings.Contains(sum.HTML, "ZA One") || strings.Contains(sum.HTML, "za-one") || strings.Contains(sum.HTML, p.FirstName) {
		t.Error("the HTML summary names a broker or the person")
	}

	// Turn it on, send one now: it goes to the account's own address.
	if rec := do(t, s, http.MethodPost, "/settings/automation?action=summary-on", false); !s.getConfig().Options.WeeklySummary {
		t.Fatalf("summary-on didn't save: %d", rec.Code)
	}
	rec := do(t, s, http.MethodPost, "/settings/automation?action=summary-send", false)
	if !strings.Contains(rec.Body.String(), "Summary sent to") {
		t.Fatalf("send now: %s", rec.Body.String())
	}
	from := s.getConfig().EmailForProfile(p).From
	if msgs := relay.Messages(); len(msgs) != 1 || !strings.Contains(msgs[0], "multipart/alternative") ||
		!strings.Contains(msgs[0], "Content-Type: text/plain") || !strings.Contains(msgs[0], "Content-Type: text/html") {
		t.Errorf("summary should go as text and HTML:\n%v", msgs)
	}
	if rc := relay.Recipients(); len(rc) != 1 || rc[0] != from {
		t.Errorf("sent to %v, want only %s", rc, from)
	}
	dir := filepath.Dir(s.configPath)
	if SummaryDue(dir, p.ID, now.Add(time.Hour)) || !SummaryDue(dir, p.ID, now.Add(SummaryEvery)) {
		t.Error("summary due-ness doesn't follow the week")
	}
}
