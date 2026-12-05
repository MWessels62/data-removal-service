package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/smtptest"
	emailtmpl "github.com/drumandbytes/delistd/internal/template"
)

// checkServer is sendServer with a South African profile that has every
// private field filled in, and brokers scoped to ZA plus an EU and a US one.
func checkServer(t *testing.T, relay *smtptest.Relay, mutate func(*config.Config)) *Server {
	t.Helper()
	s := sendServer(t, relay)
	cfg := *s.getConfig()
	cfg.Profiles = append([]config.NamedProfile(nil), cfg.Profiles...)
	p := &cfg.Profiles[0].Profile
	p.Country, p.Address, p.City, p.Phone, p.DateOfBirth = "ZA", "1 Test Street", "Cape Town", "+27 21 000 0000", "1990-01-01"
	if mutate != nil {
		mutate(&cfg)
	}
	s.config.Store(&cfg)
	s.brokers().Brokers = []broker.Broker{
		{ID: "za-one", Name: "ZA One", Email: "io@za-one.example", Region: "global", Countries: []string{"ZA"}},
		{ID: "za-two", Name: "ZA Two", Email: "io@za-two.example", Region: "global", Countries: []string{"ZA"}},
		{ID: "za-form", Name: "ZA Form Only", OptOutURL: "https://za-form.example/optout", Region: "global", Countries: []string{"ZA"}},
		{ID: "eu-one", Name: "EU One", Email: "dpo@eu-one.example", Region: "eu"},
		{ID: "us-one", Name: "US One", Email: "privacy@us-one.example", Region: "us"},
	}
	return s
}

func checkGET(s *Server, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.setupRouter().ServeHTTP(rec, loopbackRequest(http.MethodGet, path, nil))
	return rec
}

func noPrivateValues(t *testing.T, what, text string) {
	t.Helper()
	for _, v := range []string{"1 Test Street", "Cape Town", "+27 21", "1990-01-01"} {
		if strings.Contains(text, v) {
			t.Errorf("%s shows %q", what, v)
		}
	}
}

func TestCheckPageListsTheCountrysBrokersWithLetterPreviews(t *testing.T) {
	s := checkServer(t, smtptest.Start(t), nil)
	rec := checkGET(s, "/pipeline/check")
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, body)
	}
	for _, want := range []string{"Run the check", "ZA One", "ZA Two", "ZA Form Only", "POPIA section 23(1)(a)",
		"Subject: POPIA section 23(1)(a) request", "No email on file: a check needs one", "Send checks to the ticked brokers"} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	if strings.Contains(body, "EU One") || strings.Contains(body, "US One") {
		t.Error("only the brokers scoped to the profile's country are listed by default")
	}
	noPrivateValues(t, "the letter preview", body)

	if body := checkGET(s, "/pipeline/check?region=eu").Body.String(); !strings.Contains(body, "EU One") || !strings.Contains(body, "GDPR Article 15") {
		t.Error("?region=eu should add the EU broker with the GDPR letter")
	}
	if body := checkGET(s, "/pipeline/check?broker_ids=us-one").Body.String(); !strings.Contains(body, "US One") || !strings.Contains(body, "No law named") {
		t.Error("?broker_ids should add a named broker with the neutral letter")
	}
}

func TestCheckPageSendsTheTickedChecks(t *testing.T) {
	relay := smtptest.Start(t)
	s := checkServer(t, relay, nil)

	// The HTMX form of the post returns the job, so the test can wait for it.
	form := url.Values{"broker_id": {"za-one", "za-two"}}
	req := loopbackRequest(http.MethodPost, "/api/check/send", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	s.setupRouter().ServeHTTP(rec, req)
	var started struct {
		JobID string `json:"job_id"`
		Total int    `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil || started.Total != 2 {
		t.Fatalf("send checks: %d %s", rec.Code, rec.Body.String())
	}
	if st := waitForJob(t, s.jobManager.Get(started.JobID)); st != JobStatusCompleted {
		t.Fatalf("job ended %s", st)
	}

	if got := relay.Recipients(); strings.Join(got, ",") != "io@za-one.example,io@za-two.example" {
		t.Fatalf("checks went to %v", got)
	}
	for _, msg := range relay.Messages() {
		if !strings.Contains(msg, "POPIA section 23(1)(a) request") {
			t.Errorf("not the POPIA check:\n%s", msg)
		}
		noPrivateValues(t, "a check sent from the web UI", msg)
	}
	checks, _ := s.historyStore.GetBrokerStatusesForStage("default", history.StageCheck)
	removals, _ := s.historyStore.GetBrokerStatusesForStage("default", history.StageRemove)
	if len(checks) != 2 || len(removals) != 0 {
		t.Fatalf("%d check(s), %d removal request(s); want 2 and 0", len(checks), len(removals))
	}
	// The Brokers page's Send status is the removal step's, so it still reads "never".
	if badge := checkGET(s, "/api/brokers/za-one/status").Body.String(); strings.Contains(badge, "Sent") {
		t.Errorf("a check must not show as a sent removal request: %s", badge)
	}

	// The plain form post redirects to the checks in the Pipeline.
	if rec := post(t, s, "/api/check/send", url.Values{"broker_id": {"za-two"}}); rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "status=check_sent") {
		t.Errorf("form post: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	waitForJobs(t, s)

	for name, form := range map[string]url.Values{
		"nothing ticked":    {},
		"form-only broker":  {"broker_id": {"za-form"}},
		"unknown broker id": {"broker_id": {"ghost"}},
	} {
		rec := post(t, s, "/api/check/send", form)
		if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || !strings.Contains(loc, "error=") {
			t.Errorf("%s: %d %s", name, rec.Code, loc)
		}
	}
}

// waitForJobs waits until no send job is running for the default profile.
func waitForJobs(t *testing.T, s *Server) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if s.jobManager.GetActive("default") == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job still running after 10s")
}

func TestSendAllHoldsRemovalRequestsUnderCheckFirst(t *testing.T) {
	relay := smtptest.Start(t)
	s := checkServer(t, relay, func(c *config.Config) { c.Options.Flow = config.FlowCheckFirst })

	rec := post(t, s, "/api/send-all", url.Values{})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "check-first") {
		t.Fatalf("send all under check_first: %d %s", rec.Code, rec.Body.String())
	}
	if len(relay.Recipients()) != 0 {
		t.Fatal("send all sent a removal request under check_first")
	}

	// Picking the broker is the decision.
	rec = post(t, s, "/api/send-all", url.Values{"broker_ids": {"za-one"}})
	var started struct {
		JobID string `json:"job_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil || started.JobID == "" {
		t.Fatalf("send to a picked broker: %d %s", rec.Code, rec.Body.String())
	}
	waitForJob(t, s.jobManager.Get(started.JobID))
	if got := relay.Recipients(); len(got) != 1 || got[0] != "io@za-one.example" {
		t.Fatalf("relay got %v", got)
	}
	if msgs := relay.Messages(); !strings.Contains(msgs[0], "1 Test Street") {
		t.Error("a removal request is the full letter")
	}

	// The Pipeline page offers the Run check page once the flow is on.
	if body := checkGET(s, "/pipeline").Body.String(); !strings.Contains(body, `href="/pipeline/check"`) {
		t.Error("the Pipeline page should link to Run check")
	}
}

func TestCheckPageInManualModeMarksChecksSent(t *testing.T) {
	s := checkServer(t, smtptest.Start(t), func(c *config.Config) { c.Options.SendMode = "manual" })
	body := checkGET(s, "/pipeline/check").Body.String()
	if !strings.Contains(body, "Mark sent") || strings.Contains(body, "Send checks to the ticked brokers") {
		t.Fatal("manual mode should offer Mark sent, not Send")
	}
	if rec := post(t, s, "/api/check/send", url.Values{"broker_id": {"za-one"}}); !strings.Contains(rec.Header().Get("Location"), "error=") {
		t.Error("manual mode must refuse to send")
	}

	rec := post(t, s, "/api/check/za-one/mark-sent", url.Values{})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Check sent") {
		t.Fatalf("mark sent: %d %s", rec.Code, rec.Body.String())
	}
	all, _ := s.historyStore.GetAllRequests("default")
	if len(all) != 1 || all[0].Stage != history.StageCheck || all[0].SentMethod != "manual" || all[0].Template != emailtmpl.CheckPOPIA {
		t.Fatalf("recorded %+v", all)
	}
	if rec := post(t, s, "/api/check/ghost/mark-sent", url.Values{}); rec.Code != http.StatusNotFound {
		t.Errorf("unknown broker: %d", rec.Code)
	}
}
