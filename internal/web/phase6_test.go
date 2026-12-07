package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/smtptest"
)

func seedWebCheck(t *testing.T, s *Server, id string, sentAt time.Time, method string, status history.PipelineStatus) {
	t.Helper()
	if err := s.historyStore.Add(&history.Record{ProfileID: "default", BrokerID: id, BrokerName: id, Email: "io@" + id + ".example",
		Template: "access-popia", Status: history.StatusSent, SentAt: sentAt, SentMethod: method, Stage: history.StageCheck, PipelineStatus: status}); err != nil {
		t.Fatal(err)
	}
}

func TestDueChecksShowOnRunCheckAndActionRequired(t *testing.T) {
	relay := smtptest.Start(t)
	s := checkServer(t, relay, func(c *config.Config) { c.Options.Flow = config.FlowCheckFirst })
	first := time.Now().AddDate(0, 0, -40)
	seedWebCheck(t, s, "za-one", first, "smtp", history.PipelineCheckSent)
	seedWebCheck(t, s, "za-two", time.Now().AddDate(0, 0, -200), "smtp", history.PipelineNoData)

	page := checkGET(s, "/pipeline/check").Body.String()
	for _, want := range []string{"Reminder due: no reply to the check sent <time datetime=\"" + first.Format(time.RFC3339), "Re-check due", "Subject: Reminder: "} {
		if !strings.Contains(page, want) {
			t.Errorf("Run check page is missing %q", want)
		}
	}
	noPrivateValues(t, "the Run check page", page)

	pipe := checkGET(s, "/pipeline").Body.String()
	for _, want := range []string{"Reminder due", "Send reminder", "Re-check due", "Check again"} {
		if !strings.Contains(pipe, want) {
			t.Errorf("Action Required is missing %q", want)
		}
	}

	// The web send job sends the reminder wording, as the CLI does.
	req := loopbackRequest(http.MethodPost, "/api/check/send", strings.NewReader(url.Values{"broker_id": {"za-one"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	s.setupRouter().ServeHTTP(rec, req)
	var started struct {
		JobID string `json:"job_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		t.Fatalf("send: %s", rec.Body.String())
	}
	if st := waitForJob(t, s.jobManager.Get(started.JobID)); st != JobStatusCompleted {
		t.Fatalf("job ended %s", st)
	}
	msgs := relay.Messages()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "Subject: Reminder: ") {
		t.Fatalf("sent %d messages: %v", len(msgs), msgs)
	}
	noPrivateValues(t, "the web reminder", msgs[0])
}

func TestSearchAgainDueShowsOnSearchSites(t *testing.T) {
	s, _ := searchServer(t)
	cfg := *s.getConfig()
	cfg.Options.Flow = config.FlowCheckFirst
	s.config.Store(&cfg)
	if err := s.historyStore.Add(history.SearchRecord("default", "peeps", "Peeps", "privacy@peeps.example", history.SearchNotFound, "", time.Now().AddDate(0, 0, -100))); err != nil {
		t.Fatal(err)
	}
	if page := checkGET(s, "/pipeline/search").Body.String(); !strings.Contains(page, "Search again due") {
		t.Error("Search sites doesn't flag the site due a new search")
	}
	if pipe := checkGET(s, "/pipeline").Body.String(); !strings.Contains(pipe, "You last searched its site on") {
		t.Error("Action Required doesn't list the site due a new search")
	}
}

func TestComplaintInActionRequired(t *testing.T) {
	s := checkServer(t, smtptest.Start(t), nil)
	seedWebCheck(t, s, "za-one", time.Now().AddDate(0, 0, -40), "smtp", history.PipelineCheckSent)
	pipe := checkGET(s, "/pipeline").Body.String()
	if !strings.Contains(pipe, "Prepare complaint") || !strings.Contains(pipe, `href="/complaints/za-one"`) {
		t.Error("Action Required doesn't offer the complaint")
	}
	if body := checkGET(s, "/complaints/za-one").Body.String(); !strings.Contains(body, "Complaint about") {
		t.Errorf("complaint page: %.200s", body)
	}
	if rec := checkGET(s, "/complaints/za-two"); rec.Code != http.StatusNotFound {
		t.Errorf("no-complaint broker: %d", rec.Code)
	}
}

func TestBrokerTimeline(t *testing.T) {
	s := checkServer(t, smtptest.Start(t), nil)
	now := time.Now()
	seedWebCheck(t, s, "za-one", now.AddDate(0, 0, -40), "smtp", history.PipelineCheckSent)
	seedWebCheck(t, s, "za-one", now.AddDate(0, 0, -5), "smtp", history.PipelineCheckSent) // the reminder
	if err := s.historyStore.AddBrokerResponse(&history.BrokerResponse{ProfileID: "default", BrokerID: "za-one", BrokerName: "za-one",
		ResponseType: "identity_required", EmailSubject: "Please send your ID", ReceivedAt: now.AddDate(0, 0, -2)}); err != nil {
		t.Fatal(err)
	}
	page := checkGET(s, "/brokers/za-one/timeline").Body.String()
	order := []string{"Check sent", "Reminder sent", "Reply: Wants ID", "Please send your ID"}
	last := -1
	for _, want := range order {
		at := strings.Index(page, want)
		if at < 0 || at < last {
			t.Errorf("%q missing or out of order", want)
		}
		last = at
	}
	if rec := checkGET(s, "/brokers/nobody/timeline"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown broker: %d", rec.Code)
	}
	if !strings.Contains(checkGET(s, "/pipeline?view=requests").Body.String(), `href="/brokers/za-one/timeline"`) {
		t.Error("the broker's name in the Pipeline doesn't open its timeline")
	}
}

// The web UI carries this fork's name and credits Delistd in the footer.
func TestBranding(t *testing.T) {
	s := checkServer(t, smtptest.Start(t), nil)
	page := checkGET(s, "/pipeline").Body.String()
	for _, want := range []string{"<title>Pipeline - " + AppName + "</title>", ">" + AppName + "</span>", `based on <a href="https://github.com/drumandbytes/delistd"`, "MIT licence"} {
		if !strings.Contains(page, want) {
			t.Errorf("page is missing %q", want)
		}
	}
}
