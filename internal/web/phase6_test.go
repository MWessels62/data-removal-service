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
	for _, want := range []string{"Reminder due: no reply to the check sent " + first.Format("2 Jan 2006"), "Re-check due", "Subject: Reminder: "} {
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
