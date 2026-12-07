package web

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
)

// A check that needs a decision shows under Action Required, once, and leaves
// it as soon as the broker moves on.
func TestActionRequiredListsChecksThatNeedADecision(t *testing.T) {
	s := checkStepServer(t, func(c *config.Config) { c.Options.Flow = config.FlowCheckFirst })
	addCheck(t, s, "ready", time.Hour, history.PipelineCheckHoldsData)
	addCheck(t, s, "wantsid", time.Hour, history.PipelineCheckNeedsYou)
	addCheck(t, s, "waiting", time.Hour, history.PipelineCheckSent)

	body := pipelineGET(s, "/pipeline", true).Body.String()
	if strings.Count(body, `<article class="pipeline-result"`) != 2 || !strings.Contains(body, "ready broker") || !strings.Contains(body, "wantsid broker") || strings.Contains(body, "waiting broker") {
		t.Fatalf("Action Required should list the two checks needing a decision:\n%s", body)
	}
	for _, want := range []string{"Its check says it holds data", "It wants proof of identity"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	if stats := s.getPipelineStats("default"); stats.PendingTasks != 2 {
		t.Errorf("Pending Tasks card = %d, want 2", stats.PendingTasks)
	}

	// Once its removal request is sent, the ready broker leaves the list.
	addRemoval(t, s, "ready", history.PipelineEmailSent)
	body = pipelineGET(s, "/pipeline", true).Body.String()
	if strings.Contains(body, "ready broker") {
		t.Error("an approved broker should leave Action Required")
	}
}

// A broker that wants something before it answers links straight to its
// reply, which says what; with no reply stored, to the broker.
func TestNeedsYouLinksToTheReply(t *testing.T) {
	s := checkStepServer(t, func(c *config.Config) { c.Options.Flow = config.FlowCheckFirst })
	addCheck(t, s, "wantsid", time.Hour, history.PipelineCheckNeedsYou)
	body := pipelineGET(s, "/pipeline", true).Body.String()
	if !strings.Contains(body, ">View broker</a>") {
		t.Fatalf("no reply stored: want the broker link\n%s", body)
	}
	for i, subject := range []string{"Older", "Please send ID"} {
		r := &history.BrokerResponse{ProfileID: "default", BrokerID: "wantsid", BrokerName: "wantsid broker", ResponseType: "identity_required",
			EmailSubject: subject, ReceivedAt: time.Now().Add(time.Duration(i-2) * time.Minute)}
		if err := s.historyStore.AddBrokerResponse(r); err != nil {
			t.Fatal(err)
		}
	}
	latest, err := s.historyStore.LatestBrokerResponse("default", "wantsid")
	if err != nil || latest == nil || latest.EmailSubject != "Please send ID" {
		t.Fatalf("latest reply = %+v, %v", latest, err)
	}
	for _, page := range []string{"/pipeline", "/pipeline?view=requests&status=check_needs_you"} {
		body = pipelineGET(s, page, true).Body.String()
		if want := `href="/pipeline/responses/` + strconv.FormatInt(latest.ID, 10) + `" class="btn btn-secondary">Read response</a>`; !strings.Contains(body, want) {
			t.Errorf("%s: want %s\n%s", page, want, body)
		}
	}
}
