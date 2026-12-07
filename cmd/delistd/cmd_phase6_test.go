package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/smtptest"
)

func seedCheck(t *testing.T, store *history.Store, id string, sentAt time.Time, status history.PipelineStatus) {
	t.Helper()
	if err := store.Add(&history.Record{ProfileID: "default", BrokerID: id, BrokerName: id, Email: "io@" + id + ".example",
		Template: "access-popia", Status: history.StatusSent, SentAt: sentAt, SentMethod: "smtp", Stage: history.StageCheck, PipelineStatus: status}); err != nil {
		t.Fatal(err)
	}
}

// messageTo is the one relayed message whose envelope went to addr.
func messageTo(t *testing.T, rl *smtptest.Relay, addr string) string {
	t.Helper()
	var found []string
	for i, to := range rl.Recipients() {
		if to == addr {
			found = append(found, rl.Messages()[i])
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d messages to %s (all: %v)", len(found), addr, rl.Recipients())
	}
	return found[0]
}

// One reminder for a check unanswered past check_silence_days, a re-check
// once "no data held" is older than recheck_days.no_data, and nothing more
// after that until something changes.
func TestSendCheckSendsOneReminderAndRechecks(t *testing.T) {
	rl := smtptest.Start(t)
	e := newCheckEnv(t, checkConfig(rl, "  flow: check_first\n"))
	store := openStore(t, e)
	first := time.Now().AddDate(0, 0, -40)
	seedCheck(t, store, "za-one", first, history.PipelineCheckSent)
	seedCheck(t, store, "za-two", time.Now().AddDate(0, 0, -200), history.PipelineNoData)

	out, err := e.run(t, "", "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Due in the check step", "1 reminder(s) for unanswered checks: za-one", "1 re-check(s): za-two")

	out, err = e.run(t, "", "send", "--stage", "check")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Includes 1 reminder(s) for unanswered checks and 1 re-check(s)", "3 checks sent")
	reminder := messageTo(t, rl, "io@za-one.example")
	if !strings.Contains(reminder, "Subject: Reminder: ") || !strings.Contains(reminder, "I sent you the request below on "+first.Format("2 January 2006")) {
		t.Errorf("the reminder isn't marked as one:\n%s", reminder)
	}
	recheck := messageTo(t, rl, "io@za-two.example")
	if strings.Contains(recheck, "Reminder") || !strings.Contains(recheck, "POPIA section 23(1)(a)") {
		t.Errorf("the re-check isn't a plain check:\n%s", recheck)
	}
	for i, msg := range rl.Messages() {
		mustNotLeak(t, "message "+string(rune('0'+i)), msg)
	}

	// The reminder is the only one: the next run has nothing to send.
	before := len(rl.Messages())
	out, err = e.run(t, "", "send", "--stage", "check")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "none is due a reminder or a re-check")
	if len(rl.Messages()) != before {
		t.Error("a second reminder went out")
	}
	all, _ := store.GetAllRequests("default")
	if due := history.DueChecks(all, history.DueSettings{Reminders: true}, time.Now().AddDate(0, 0, 60)); len(due) != 0 {
		// 60 days on, za-one has had its reminder, and the fresh checks get theirs.
		for _, d := range due {
			if d.BrokerID == "za-one" {
				t.Errorf("za-one is due %s again after its reminder", d.Kind)
			}
		}
	}
}

func TestSendCheckReminderOffWithCheckReminderNever(t *testing.T) {
	rl := smtptest.Start(t)
	e := newCheckEnv(t, checkConfig(rl, "  check_reminder: never\n"))
	seedCheck(t, openStore(t, e), "za-one", time.Now().AddDate(0, 0, -40), history.PipelineCheckSent)
	if _, err := e.run(t, "", "send", "--stage", "check", "--broker", "za-one"); err != nil {
		t.Fatal(err)
	}
	if len(rl.Messages()) != 0 {
		t.Error("a reminder went out with check_reminder: never")
	}
}

// Under check_first a scheduled run sends the due checks and, by default,
// no removal request at all.
func TestAutoCheckFirstSendsChecksAndHoldsRemovals(t *testing.T) {
	rl := smtptest.Start(t)
	e := newCheckEnv(t, checkConfig(rl, "  flow: check_first\n"))
	out, err := e.run(t, "", "auto", "--once")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Step 1 · Check", "Step 2 · Removal", "removal requests only go to brokers you name")
	if got := strings.Join(rl.Recipients(), ","); got != "io@za-one.example,io@za-two.example,io@za-three.example" {
		t.Fatalf("auto sent to %s", got)
	}
	for _, msg := range rl.Messages() {
		mustNotLeak(t, "an auto check", msg)
	}
}

// unverifiable_brokers: minimal gives brokers no check covers a removal
// request with the name and email only; people-search sites still wait for
// your own search.
func TestAutoCheckFirstMinimalLettersForUnverifiable(t *testing.T) {
	rl := smtptest.Start(t)
	e := newCheckEnv(t, checkConfig(rl, "  flow: check_first\n  unverifiable_brokers: minimal\n"))
	out, err := e.run(t, "", "auto", "--once")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "unverifiable_brokers is minimal: 1 broker(s)")
	letter := messageTo(t, rl, "dpo@eu-one.example")
	if !strings.Contains(letter, "Thandi Testperson") || !strings.Contains(letter, "thandi@example.invalid") {
		t.Errorf("the minimal letter lacks the name or email:\n%s", letter)
	}
	mustNotLeak(t, "the minimal removal letter", letter)
	for _, to := range rl.Recipients() {
		if to == "privacy@us-one.example" {
			t.Error("a people-search site got a removal letter without being searched")
		}
	}
	all, _ := openStore(t, e).GetAllRequests("default")
	var eu *history.Record
	for i := range all {
		if all[i].BrokerID == "eu-one" {
			eu = &all[i]
		}
	}
	if eu == nil || eu.Stage != history.StageRemove || !eu.MinimalProfile {
		t.Fatalf("eu-one row = %+v", eu)
	}

	exportPath := filepath.Join(t.TempDir(), "evidence.json")
	if _, err = e.run(t, "", "export", "--format", "json", "-o", exportPath); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatal(err)
	}
	var rep struct {
		Brokers []struct {
			BrokerID string `json:"broker_id"`
			Requests []struct {
				Minimal bool   `json:"minimal_profile"`
				Body    string `json:"reconstructed_body"`
			} `json:"requests"`
		} `json:"brokers"`
	}
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatal(err)
	}
	checked := false
	for _, b := range rep.Brokers {
		if b.BrokerID != "eu-one" {
			continue
		}
		for _, r := range b.Requests {
			checked = true
			if !r.Minimal || !strings.Contains(r.Body, "Thandi Testperson") {
				t.Errorf("export: minimal %v, body:\n%s", r.Minimal, r.Body)
			}
			mustNotLeak(t, "the minimal letter's reconstruction", r.Body)
		}
	}
	if !checked {
		t.Error("eu-one isn't in the export")
	}
}

func TestAutoCheckFirstFullLettersForUnverifiable(t *testing.T) {
	rl := smtptest.Start(t)
	e := newCheckEnv(t, checkConfig(rl, "  flow: check_first\n  unverifiable_brokers: full\n"))
	if _, err := e.run(t, "", "auto", "--once"); err != nil {
		t.Fatal(err)
	}
	if letter := messageTo(t, rl, "dpo@eu-one.example"); !strings.Contains(letter, "1 Test Street") {
		t.Errorf("full should send the full letter:\n%s", letter)
	}
}

// auto_advance: a scheduled run sends the full removal letter to brokers
// that are Ready for removal. Without it they wait for you.
func TestAutoAdvance(t *testing.T) {
	for _, on := range []bool{false, true} {
		rl := smtptest.Start(t)
		extra := "  flow: check_first\n"
		if on {
			extra += "  auto_advance: true\n"
		}
		e := newCheckEnv(t, checkConfig(rl, extra))
		store := openStore(t, e)
		for _, id := range []string{"za-one", "za-two", "za-three"} {
			seedCheck(t, store, id, time.Now().AddDate(0, 0, -5), history.PipelineCheckSent)
		}
		if err := store.UpdatePipelineStatusForStage("default", "za-one", history.StageCheck, history.PipelineCheckHoldsData); err != nil {
			t.Fatal(err)
		}
		if _, err := e.run(t, "", "auto", "--once"); err != nil {
			t.Fatal(err)
		}
		sent := strings.Join(rl.Recipients(), ",")
		if on && (sent != "io@za-one.example" || !strings.Contains(rl.Messages()[0], "1 Test Street")) {
			t.Errorf("auto_advance on: sent to %q", sent)
		}
		if !on && sent != "" {
			t.Errorf("auto_advance off: sent to %q", sent)
		}
	}
}

// Without check_first nothing about a scheduled run changes.
func TestAutoRemoveAllUnchanged(t *testing.T) {
	rl := smtptest.Start(t)
	e := newCheckEnv(t, checkConfig(rl, ""))
	out, err := e.run(t, "", "auto", "--once")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "Step 1 · Check") {
		t.Error("remove_all ran the check step")
	}
	if !strings.Contains(messageTo(t, rl, "dpo@eu-one.example"), "1 Test Street") {
		t.Error("remove_all should send the full letter as before")
	}
}

// check_plus_address: the check asks for replies at you+<broker>@..., with
// that as Reply-To, and keeps your plain address for the broker's lookup.
func TestCheckPlusAddress(t *testing.T) {
	rl := smtptest.Start(t)
	e := newCheckEnv(t, checkConfig(rl, "  check_plus_address: true\n"))
	if _, err := e.run(t, "", "send", "--stage", "check", "--broker", "za-one"); err != nil {
		t.Fatal(err)
	}
	msg := messageTo(t, rl, "io@za-one.example")
	for _, want := range []string{"Reply-To: thandi+za-one@example.invalid", "Please reply in writing to thandi+za-one@example.invalid", "Email address: thandi@example.invalid"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message is missing %q:\n%s", want, msg)
		}
	}
	mustNotLeak(t, "a plus-addressed check", msg)

	// A removal request is unchanged.
	if _, err := e.run(t, "", "send", "--broker", "eu-one"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(messageTo(t, rl, "dpo@eu-one.example"), "Reply-To:") {
		t.Error("a removal request got a Reply-To")
	}
}

// A check unanswered past its deadline gets a complaint pack that follows the
// Information Regulator's Form 5 for a South African profile.
func TestComplaintCommand(t *testing.T) {
	e := newCheckEnv(t, checkConfig(smtptest.Start(t), ""))
	seedCheck(t, openStore(t, e), "za-one", time.Now().AddDate(0, 0, -40), history.PipelineCheckSent)
	out, err := e.run(t, "", "complaint")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "1 broker(s) past their reply deadline", "za-one")
	path := filepath.Join(t.TempDir(), "c.html")
	if _, err := e.run(t, "", "complaint", "za-one", "-o", path); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	for _, want := range []string{"eService Portal", "Form 5", "section 23(1)(a) of POPIA", "Testperson", "add it yourself"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("pack misses %q", want)
		}
	}
	if _, err := e.run(t, "", "complaint", "za-two"); err == nil {
		t.Error("a broker with no requests got a complaint")
	}
}

// options.weekly_summary: the cycle mails the profile's own address once,
// and not again within the week.
func TestAutoSendsTheWeeklySummaryOnce(t *testing.T) {
	rl := smtptest.Start(t)
	e := newCheckEnv(t, checkConfig(rl, "  flow: check_first\n  weekly_summary: true\n"))
	out, err := e.run(t, "", "auto", "--once")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "weekly summary, to its own address")
	summaries := 0
	for _, m := range rl.Messages() {
		if strings.Contains(m, "weekly summary") {
			summaries++
			mustNotLeak(t, "the weekly summary", m)
			if strings.Contains(m, "za-one") || strings.Contains(m, "ZA One") {
				t.Error("the summary names a broker")
			}
		}
	}
	if summaries != 1 {
		t.Fatalf("%d summaries sent, want 1", summaries)
	}
	before := len(rl.Messages())
	if _, err := e.run(t, "", "auto", "--once"); err != nil {
		t.Fatal(err)
	}
	for _, m := range rl.Messages()[before:] {
		if strings.Contains(m, "weekly summary") {
			t.Error("a second summary went out within the week")
		}
	}
}
