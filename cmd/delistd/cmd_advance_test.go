package main

import (
	"strings"
	"testing"

	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/smtptest"
)

// Phase 4's "done when": approving a Ready-for-removal broker sends its
// removal request (the full letter), and the broker leaves that card.
func TestAdvanceSendsOnlyApprovedRemovalRequests(t *testing.T) {
	rl := smtptest.Start(t)
	e := newCheckEnv(t, checkConfig(rl, "  flow: check_first\n"))

	out, err := e.run(t, "", "advance")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "No broker is Ready for removal")

	if _, err := e.run(t, "", "send", "--stage", "check"); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, e)
	for _, id := range []string{"za-one", "za-two"} {
		if err := store.UpdatePipelineStatusForStage("default", id, history.StageCheck, history.PipelineCheckHoldsData); err != nil {
			t.Fatal(err)
		}
	}
	checks := len(rl.Messages())

	out, err = e.run(t, "", "advance", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "2 broker(s) say they hold data about you",
		"it gives them your address, your phone number, your date of birth, your other email addresses",
		"ZA One (za-one)", "ZA Two (za-two)", "Dry run complete: 2 brokers would receive emails")
	if len(rl.Messages()) != checks {
		t.Fatal("a dry run sent mail")
	}

	// Approve the first, skip the second.
	out, err = e.run(t, "s\nn\n", "advance")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Complete: 1 sent, 0 failed")
	msgs := rl.Messages()
	if len(msgs) != checks+1 || !strings.Contains(msgs[checks], "To: io@za-one.example") || !strings.Contains(msgs[checks], "1 Test Street") {
		t.Fatalf("expected one full removal letter to za-one, got %d new message(s)", len(msgs)-checks)
	}
	out, _ = e.run(t, "", "pipeline")
	mustContain(t, out, "Ready for removal:   1", "Email sent:            1", "za-two")

	out, _ = e.run(t, "", "advance", "--yes")
	mustContain(t, out, "Complete: 1 sent, 0 failed")
	out, _ = e.run(t, "", "advance")
	mustContain(t, out, "No broker is Ready for removal")

	if _, err := e.run(t, "", "advance", "--yes", "--broker", "us-one"); err == nil || !strings.Contains(err.Error(), "Ready for removal") {
		t.Errorf("advancing a broker that isn't ready: %v", err)
	}
}
