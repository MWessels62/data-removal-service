package web

import (
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
)

// An agent's batch can hold checks and removal requests; the approval page
// must say which is which, since that is what the person is approving.
func TestAutomationPageLabelsChecks(t *testing.T) {
	s := smokeServer(t)
	preview := `{"plan_id":"plan-1","profile_id":"default","emails":[` +
		`{"broker_id":"za-one","stage":"check","to":"io@za-one.example","from":"me@example.com","subject":"POPIA section 23(1)(a) request","body":"..."},` +
		`{"broker_id":"spokeo","to":"privacy@spokeo.com","from":"me@example.com","subject":"GDPR Data Erasure Request","body":"..."}]}`
	if err := s.historyStore.CreateBatchApproval(history.BatchApproval{PlanID: "plan-1", ProfileID: "default", Digest: "d", Preview: preview, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	body := checkGET(s, "/automation").Body.String()
	if !strings.Contains(body, "Check: name and email only") || !strings.Contains(body, "Removal request") {
		t.Fatalf("approval page doesn't say which email is a check:\n%s", body)
	}
	if strings.Index(body, "Check: name and email only") > strings.Index(body, "io@za-one.example") {
		t.Error("the check label should sit on the check's own line")
	}
}
