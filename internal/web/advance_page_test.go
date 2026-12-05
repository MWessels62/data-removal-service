package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/smtptest"
)

func TestAdvancePageSendsTheApprovedRemovalRequests(t *testing.T) {
	relay := smtptest.Start(t)
	s := checkServer(t, relay, func(c *config.Config) { c.Options.Flow = config.FlowCheckFirst })
	for _, id := range []string{"za-one", "za-two"} {
		if err := s.historyStore.Add(&history.Record{ProfileID: "default", BrokerID: id, BrokerName: id, Email: "io@" + id + ".example", Status: history.StatusSent, Stage: history.StageCheck, PipelineStatus: history.PipelineCheckHoldsData}); err != nil {
			t.Fatal(err)
		}
	}

	if body := checkGET(s, "/pipeline").Body.String(); !strings.Contains(body, "Send removal (2 ready)") {
		t.Error("the Pipeline page should offer the ready brokers")
	}
	body := checkGET(s, "/pipeline/advance").Body.String()
	for _, want := range []string{"Send removal requests", "za-one", "za-two", "your address", "your phone number", "your date of birth", "1 Test Street"} {
		if !strings.Contains(body, want) {
			t.Errorf("advance page is missing %q", want)
		}
	}

	// Only Ready brokers can be sent from here.
	if rec := post(t, s, "/api/advance", url.Values{"broker_id": {"us-one"}}); !strings.Contains(rec.Header().Get("Location"), "error=") {
		t.Error("a broker that isn't ready must be refused")
	}

	form := url.Values{"broker_id": {"za-one"}}
	req := loopbackRequest(http.MethodPost, "/api/advance", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	s.setupRouter().ServeHTTP(rec, req)
	var started struct {
		JobID string `json:"job_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil || started.JobID == "" {
		t.Fatalf("advance: %d %s", rec.Code, rec.Body.String())
	}
	waitForJob(t, s.jobManager.Get(started.JobID))
	if got := relay.Recipients(); len(got) != 1 || got[0] != "io@za-one.example" {
		t.Fatalf("relay got %v", got)
	}

	ready, _ := s.historyStore.ReadyForRemoval("default")
	if len(ready) != 1 || ready[0].BrokerID != "za-two" {
		t.Errorf("za-one should have left Ready for removal: %+v", ready)
	}
	// The Requests view tells za-one's story across both steps.
	reqs := pipelineGET(s, "/pipeline?view=requests", true).Body.String()
	if !strings.Contains(reqs, "Check: Ready for removal") || !strings.Contains(reqs, "→ Removal: Email sent") {
		t.Errorf("journey line missing from the Requests view")
	}
}
