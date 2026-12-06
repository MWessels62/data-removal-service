package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/smtptest"
	"github.com/drumandbytes/delistd/internal/template"
)

// sendingService is testService switched to send through a relay, with a
// profile that has an address, so a test can see it stays out of checks.
func sendingService(t *testing.T) (*Service, *smtptest.Relay) {
	t.Helper()
	s := testService(t)
	rl := smtptest.Start(t)
	cfg, err := config.Load(s.opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Email = rl.Email("alice@example.com")
	cfg.Options.SendMode, cfg.Options.DailySendLimit, cfg.Options.RateLimitMs = "", 10, 1
	cfg.Profiles[0].Address, cfg.Profiles[0].City, cfg.Profiles[0].DateOfBirth = "1 Test Street", "Cape Town", "1990-01-01"
	if err := config.Save(s.opts.ConfigPath, cfg); err != nil {
		t.Fatal(err)
	}
	return s, rl
}

func TestPrepareBatchPreviewsChecksWithTheMinimalProfile(t *testing.T) {
	s, _ := sendingService(t)
	preview, err := s.prepare(context.Background(), prepareInput{BrokerIDs: []string{"two"}, CheckBrokerIDs: []string{"one"}})
	if err != nil {
		t.Fatal(err)
	}
	emails := preview["emails"].([]map[string]any)
	if len(emails) != 2 {
		t.Fatalf("want a removal draft and a check draft, got %v", emails)
	}
	var check, removal map[string]any
	for _, e := range emails {
		if e["stage"] == "check" {
			check = e
		} else {
			removal = e
		}
	}
	if check == nil || check["broker_id"] != "one" || !strings.HasPrefix(check["subject"].(string), "GDPR Article 15 request") {
		t.Fatalf("check draft: %v", check)
	}
	for _, private := range []string{"1 Test Street", "Cape Town", "1990-01-01"} {
		if strings.Contains(check["body"].(string), private) {
			t.Errorf("the check preview shows %q", private)
		}
	}
	if removal == nil || !strings.Contains(removal["body"].(string), "1 Test Street") {
		t.Error("the removal draft is still the full letter")
	}
	if _, err := s.prepare(context.Background(), prepareInput{CheckBrokerIDs: []string{"ghost"}}); err == nil {
		t.Error("an unknown broker can't be checked")
	}
}

func TestSendCheckThroughAnApprovedBatch(t *testing.T) {
	s, rl := sendingService(t)
	ctx := context.Background()

	id := beginTestBatch(t, s, prepareInput{BrokerIDs: []string{"one"}, CheckBrokerIDs: []string{"one"}})
	if _, err := s.sendCheck(ctx, checkInput{BatchID: id, BrokerID: "two"}); err == nil || !strings.Contains(err.Error(), "outside the approved check batch") {
		t.Fatalf("check outside the batch: %v", err)
	}
	out, err := s.sendCheck(ctx, checkInput{BatchID: id, BrokerID: "one"})
	if err != nil || out["sent"] != true || !strings.Contains(out["note"].(string), "check") {
		t.Fatalf("send_check: %v %v", out, err)
	}
	// The removal request for the same broker in the same batch isn't blocked
	// by the check: its own cooldown, its own journal entry.
	out, err = s.send(ctx, sendInput{BatchID: id, BrokerID: "one"})
	if err != nil || out["sent"] != true {
		t.Fatalf("send_request after a check: %v %v", out, err)
	}
	msgs := rl.Messages()
	if len(msgs) != 2 || !strings.Contains(msgs[0], "GDPR Article 15 request") || strings.Contains(msgs[0], "1 Test Street") ||
		!strings.Contains(msgs[1], "GDPR Data Erasure Request") {
		t.Fatalf("sent %d message(s); first must be the minimal check, second the removal letter", len(msgs))
	}

	all, _ := s.store.GetAllRequests("alice")
	if len(all) != 2 || all[0].Stage != history.StageCheck || all[0].Template != template.CheckGDPR || all[1].Stage != history.StageRemove {
		t.Fatalf("history: %+v", all)
	}

	// A check is sent once.
	s.endBatch()
	id = beginTestBatch(t, s, prepareInput{CheckBrokerIDs: []string{"one"}})
	if out, err := s.sendCheck(ctx, checkInput{BatchID: id, BrokerID: "one"}); err != nil || out["skipped"] != "already checked" {
		t.Fatalf("second check: %v %v", out, err)
	}
	// And send_request still refuses a broker that was only approved for a check.
	if _, err := s.send(ctx, sendInput{BatchID: id, BrokerID: "one"}); err == nil || !strings.Contains(err.Error(), "outside the approved email batch") {
		t.Fatalf("removal for a check-only approval: %v", err)
	}
}

func TestStatusListsReadyForRemoval(t *testing.T) {
	s, _ := sendingService(t)
	if err := s.store.Add(&history.Record{ProfileID: "alice", BrokerID: "one", BrokerName: "One", Status: history.StatusSent, Stage: history.StageCheck, PipelineStatus: history.PipelineCheckHoldsData}); err != nil {
		t.Fatal(err)
	}
	out, err := s.status(context.Background(), emptyInput{})
	if err != nil {
		t.Fatal(err)
	}
	if ids, _ := out["ready_for_removal"].([]string); len(ids) != 1 || ids[0] != "one" {
		t.Fatalf("get_status ready_for_removal = %v", out["ready_for_removal"])
	}
}

// send_check sends a check that is due a reminder, as the reminder, and the
// batch preview shows that wording. After the reminder it waits again.
func TestSendCheckSendsTheDueReminder(t *testing.T) {
	s, rl := sendingService(t)
	ctx := context.Background()
	first := time.Now().AddDate(0, 0, -40)
	if err := s.store.Add(&history.Record{ProfileID: "alice", BrokerID: "one", BrokerName: "one", Email: "one@example.test",
		Template: template.CheckGDPR, Status: history.StatusSent, SentAt: first, SentMethod: "smtp", Stage: history.StageCheck}); err != nil {
		t.Fatal(err)
	}

	preview, err := s.prepare(ctx, prepareInput{CheckBrokerIDs: []string{"one"}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(preview)
	if !strings.Contains(string(raw), `"due":"reminder"`) || !strings.Contains(string(raw), `"subject":"Reminder: `) {
		t.Errorf("the preview doesn't show the reminder: %s", raw)
	}

	id := beginTestBatch(t, s, prepareInput{CheckBrokerIDs: []string{"one"}})
	out, err := s.sendCheck(ctx, checkInput{BatchID: id, BrokerID: "one"})
	if err != nil || out["sent"] != true || !strings.Contains(out["note"].(string), "reminder") {
		t.Fatalf("send_check: %v %v", out, err)
	}
	msgs := rl.Messages()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "Subject: Reminder: ") || !strings.Contains(msgs[0], first.Format("2 January 2006")) || strings.Contains(msgs[0], "1 Test Street") {
		t.Fatalf("sent %d message(s): %v", len(msgs), msgs)
	}

	s.endBatch()
	id = beginTestBatch(t, s, prepareInput{CheckBrokerIDs: []string{"one"}})
	if out, err := s.sendCheck(ctx, checkInput{BatchID: id, BrokerID: "one"}); err != nil || out["skipped"] != "already checked" {
		t.Fatalf("a second reminder: %v %v", out, err)
	}
}
