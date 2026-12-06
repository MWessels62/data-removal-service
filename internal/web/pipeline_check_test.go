package web

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
)

// checkStepServer is a test server whose config can be adjusted first.
func checkStepServer(t *testing.T, mutate func(*config.Config)) *Server {
	t.Helper()
	cfg := testConfig("default", "other")
	if mutate != nil {
		mutate(cfg)
	}
	s := newTestServer(t, cfg)
	store, err := history.NewStore(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	s.historyStore = store
	return s
}

func addCheck(t *testing.T, s *Server, id string, ago time.Duration, status history.PipelineStatus) {
	t.Helper()
	if err := s.historyStore.Add(&history.Record{BrokerID: id, BrokerName: id + " broker", Email: id + "@example.com", Status: history.StatusSent, SentAt: time.Now().Add(-ago), Stage: history.StageCheck}); err != nil {
		t.Fatal(err)
	}
	if status != history.PipelineCheckSent {
		if err := s.historyStore.UpdatePipelineStatus("default", id, status); err != nil {
			t.Fatal(err)
		}
	}
}

func addRemoval(t *testing.T, s *Server, id string, status history.PipelineStatus) {
	t.Helper()
	if err := s.historyStore.Add(&history.Record{BrokerID: id, BrokerName: id + " broker", Email: id + "@example.com", Status: history.StatusSent, SentAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if status != history.PipelineEmailSent {
		if err := s.historyStore.UpdatePipelineStatus("default", id, status); err != nil {
			t.Fatal(err)
		}
	}
}

// cardCount reads the number shown on the card with this label.
func cardCount(t *testing.T, body, label string) int {
	t.Helper()
	re := regexp.MustCompile(regexp.QuoteMeta(label) + `</span>\s*<span class="num text-2xl text-primary">(\d+)</span>`)
	m := re.FindStringSubmatch(body)
	if m == nil {
		return 0 // empty cards are hidden
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

func TestPipelineWithoutTheCheckStepIsUnchanged(t *testing.T) {
	s := checkStepServer(t, nil)
	addRemoval(t, s, "acme", history.PipelineConfirmed)
	body := pipelineGET(s, "/pipeline", false).Body.String()
	requests := pipelineGET(s, "/pipeline?view=requests", false).Body.String()
	for _, absent := range []string{"Step 1", "Step 2", `class="pipeline-steps"`, "Ready for Removal", "check_sent", "optgroup"} {
		if strings.Contains(body, absent) || strings.Contains(requests, absent) {
			t.Errorf("a setup that never uses the check step should not see %q", absent)
		}
	}
	if !strings.Contains(body, `aria-label="Pipeline status filters"`) || cardCount(t, body, "Confirmed") != 1 {
		t.Error("the flat card row should be exactly as before")
	}
}

func TestPipelineShowsTheCheckStepWhenTheFlowIsOn(t *testing.T) {
	s := checkStepServer(t, func(c *config.Config) { c.Options.Flow = config.FlowCheckFirst })
	addCheck(t, s, "waiting", time.Hour, history.PipelineCheckSent)
	addCheck(t, s, "ready", time.Hour, history.PipelineCheckHoldsData)
	addCheck(t, s, "needs", time.Hour, history.PipelineCheckNeedsYou)
	addCheck(t, s, "nothing", time.Hour, history.PipelineCheckNotFound)
	// "approved" passed its check, and the removal request that followed is its latest row.
	addCheck(t, s, "approved", 48*time.Hour, history.PipelineCheckHoldsData)
	addRemoval(t, s, "approved", history.PipelineEmailSent)
	addRemoval(t, s, "done", history.PipelineConfirmed)

	body := pipelineGET(s, "/pipeline", false).Body.String()
	for _, want := range []string{"Step 1 · Check", "Step 2 · Removal", "Outcome", "Tasks", `class="pipeline-steps"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing the %q heading", want)
		}
	}
	for label, want := range map[string]int{
		"Check Sent": 1, "Needs You": 1, "Ready for Removal": 1, "No Reply": 0,
		"Email Sent": 1, "Confirmed": 1, "Not Found": 1,
	} {
		if got := cardCount(t, body, label); got != want {
			t.Errorf("card %q shows %d, want %d", label, got, want)
		}
	}
	// "Confirmed", the end of a removal, is the first thing under Outcome and comes after both steps.
	order := []string{"Step 1 · Check", "Step 2 · Removal", "Outcome", "Confirmed</span>", "Tasks"}
	last := -1
	for _, marker := range order {
		at := strings.Index(body, marker)
		if at < last {
			t.Errorf("%q is out of order in the page", marker)
		}
		last = at
	}
	if !strings.Contains(pipelineGET(s, "/pipeline?view=requests", false).Body.String(), `<optgroup label="Step 1 · Check">`) {
		t.Error("the status filter should offer the check statuses")
	}
}

func TestPipelineShowsTheCheckStepOnceAnyBrokerIsInIt(t *testing.T) {
	s := checkStepServer(t, nil) // flow is off
	addCheck(t, s, "acme", time.Hour, history.PipelineCheckSent)
	body := pipelineGET(s, "/pipeline", false).Body.String()
	if !strings.Contains(body, "Step 1 · Check") || cardCount(t, body, "Check Sent") != 1 {
		t.Error("a broker already in the check step must not be hidden because the flow was switched off")
	}
}

func TestPipelineRequestsViewFiltersAndLabelsTheCheckStep(t *testing.T) {
	s := checkStepServer(t, func(c *config.Config) { c.Options.Flow = config.FlowCheckFirst })
	addCheck(t, s, "ready", time.Hour, history.PipelineCheckHoldsData)
	addRemoval(t, s, "plain", history.PipelineEmailSent)

	body := pipelineGET(s, "/pipeline?view=requests&status=check_holds_data", true).Body.String()
	if strings.Count(body, `<article class="pipeline-result"`) != 1 || !strings.Contains(body, "ready broker") || strings.Contains(body, "plain broker") {
		t.Fatalf("the drill-down should list only the broker that is ready for removal:\n%s", body)
	}
	if !strings.Contains(body, "Ready for removal") || !strings.Contains(body, `chip chip-neutral">Check</span>`) {
		t.Error("the row should carry its status and its step")
	}
	if !strings.Contains(body, `aria-current="true"`) {
		t.Error("the selected card should be marked")
	}

	all := pipelineGET(s, "/pipeline?view=requests", true).Body.String()
	if !strings.Contains(all, `chip chip-neutral">Removal</span>`) || !strings.Contains(all, `chip chip-neutral">Check</span>`) {
		t.Error("with the check step on, every request row says which step it is in")
	}
}

func TestPipelineNoReplyCardFollowsTheConfiguredWindow(t *testing.T) {
	s := checkStepServer(t, func(c *config.Config) { c.Options.Flow = config.FlowCheckFirst })
	addCheck(t, s, "quiet", 40*24*time.Hour, history.PipelineCheckSent)
	body := pipelineGET(s, "/pipeline", false).Body.String()
	if cardCount(t, body, "No Reply") != 1 || cardCount(t, body, "Check Sent") != 0 {
		t.Error("a 40-day-old unanswered check is 'No reply' under the 30-day default")
	}
	drill := pipelineGET(s, "/pipeline?status=check_no_reply", true).Body.String()
	if !strings.Contains(drill, "quiet broker") || !strings.Contains(drill, "No reply") {
		t.Error("the No Reply card should drill down to the silent broker")
	}

	s = checkStepServer(t, func(c *config.Config) {
		c.Options.Flow = config.FlowCheckFirst
		c.Options.CheckSilenceDays = 60
	})
	addCheck(t, s, "quiet", 40*24*time.Hour, history.PipelineCheckSent)
	body = pipelineGET(s, "/pipeline", false).Body.String()
	if cardCount(t, body, "No Reply") != 0 || cardCount(t, body, "Check Sent") != 1 {
		t.Error("inside a 60-day window the same check is still just sent")
	}
}

func TestPipelineLabelsForTheCheckStatuses(t *testing.T) {
	for kind, want := range map[string]string{
		"check_sent": "Check sent", "check_needs_you": "Check needs you", "check_holds_data": "Ready for removal",
		"check_not_found": "Not found", "check_no_reply": "No reply", "confirmed": "Confirmed",
	} {
		if got := pipelineLabel(kind); got != want {
			t.Errorf("pipelineLabel(%q) = %q, want %q", kind, got, want)
		}
	}
	if stepLabel(history.StageCheck) != "Check" || stepLabel(history.StageRemove) != "Removal" || stepLabel("") != "Removal" {
		t.Error("stepLabel should call anything but a check a removal")
	}
}

// Empty cards are left out, and a step with nothing in it says so once.
func TestPipelineHidesEmptyCards(t *testing.T) {
	s := checkStepServer(t, func(c *config.Config) { c.Options.Flow = config.FlowCheckFirst })
	addCheck(t, s, "waiting", time.Hour, history.PipelineCheckSent)
	body := pipelineGET(s, "/pipeline", false).Body.String()
	for _, hidden := range []string{">Needs You<", ">Email Sent<", ">Rejected<"} {
		if strings.Contains(body, hidden) {
			t.Errorf("an empty card %s is shown", hidden)
		}
	}
	if !strings.Contains(body, ">Check Sent<") || !strings.Contains(body, "Nothing here yet") || !strings.Contains(body, `pipeline-step-total">&middot; 1`) {
		t.Error("the step with a broker should show its card and total, the empty steps one quiet line")
	}
	// The card being filtered on stays, even when empty.
	if drill := pipelineGET(s, "/pipeline?view=requests&status=check_no_reply", false).Body.String(); !strings.Contains(drill, ">No Reply<") {
		t.Error("the selected empty card disappeared")
	}
}
