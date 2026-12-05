package web

import (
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
