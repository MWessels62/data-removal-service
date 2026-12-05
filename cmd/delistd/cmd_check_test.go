package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/smtptest"
	emailtmpl "github.com/drumandbytes/delistd/internal/template"
)

// checkBrokersYAML has four brokers scoped to South Africa (one with a web form
// only), plus an EU and a US broker that no check reaches unless named.
const checkBrokersYAML = `brokers:
  - id: za-one
    name: ZA One
    email: io@za-one.example
    region: global
    countries: [ZA]
    category: marketing
  - id: za-two
    name: ZA Two
    email: io@za-two.example
    region: global
    countries: [ZA]
    category: marketing
  - id: za-three
    name: ZA Three
    email: io@za-three.example
    region: global
    countries: [ZA]
    category: background-check
  - id: za-form
    name: ZA Form Only
    opt_out_url: https://za-form.example/optout
    region: global
    countries: [ZA]
    category: marketing
  - id: eu-one
    name: EU One
    email: dpo@eu-one.example
    region: eu
    category: marketing
  - id: us-one
    name: US One
    email: privacy@us-one.example
    website: https://www.us-one.example
    region: us
    category: people-search
`

// checkConfig is a South African profile with every private field filled in,
// sending through rl.
func checkConfig(rl *smtptest.Relay, extra string) string {
	return `profiles:
  - id: default
    first_name: Thandi
    last_name: Testperson
    email: thandi@example.invalid
    additional_emails: [old.thandi@example.invalid]
    address: 1 Test Street
    city: Cape Town
    zip_code: "8001"
    phone: "+27 21 000 0000"
    date_of_birth: "1990-01-01"
    country: ZA
email:
  from: thandi@example.invalid
  smtp:
    host: ` + rl.Host + `
    port: ` + strconv.Itoa(rl.Port) + `
    use_tls: false
options:
  template: gdpr
  rate_limit_ms: 1
` + extra
}

func newCheckEnv(t *testing.T, cfgYAML string) *cliEnv {
	t.Helper()
	e := newCLIEnv(t, cfgYAML)
	if err := os.WriteFile(e.brokersPath, []byte(checkBrokersYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	return e
}

var privateValues = []string{"1 Test Street", "Cape Town", "8001", "+27 21", "1990-01-01", "old.thandi"}

func mustNotLeak(t *testing.T, what, text string) {
	t.Helper()
	for _, v := range privateValues {
		if strings.Contains(text, v) {
			t.Errorf("%s contains %q", what, v)
		}
	}
}

func openStore(t *testing.T, e *cliEnv) *history.Store {
	t.Helper()
	store, err := history.NewStore(history.DBPathFor(e.cfgPath))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

// TestSendCheckEndToEnd is Phase 2's "done when": checks go to three brokers
// through a real SMTP exchange, carry only the name and email, show as Check
// sent, and no removal request goes out.
func TestSendCheckEndToEnd(t *testing.T) {
	rl := smtptest.Start(t)
	e := newCheckEnv(t, checkConfig(rl, ""))

	out, err := e.run(t, "", "send", "--stage", "check", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Checking the 4 broker(s) scoped to South Africa", "Would send: POPIA section 23(1)(a) request",
		"Skipping 1 broker(s) with no email address", "Dry run complete: 3 brokers would receive a check")
	if len(rl.Recipients()) != 0 {
		t.Fatal("dry run sent mail")
	}

	out, err = e.run(t, "", "send", "--stage", "check")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Sending checks to 3 brokers (name and email only)", `Complete: 3 checks sent, 0 failed. They show as "Check sent"`)
	if got := rl.Recipients(); strings.Join(got, ",") != "io@za-one.example,io@za-two.example,io@za-three.example" {
		t.Fatalf("checks went to %v", got)
	}
	for i, msg := range rl.Messages() {
		if !strings.Contains(msg, "POPIA section 23(1)(a) request") || !strings.Contains(msg, "Thandi Testperson") || !strings.Contains(msg, "thandi@example.invalid") {
			t.Errorf("message %d is not the POPIA check:\n%s", i, msg)
		}
		mustNotLeak(t, "a sent check", msg)
	}

	out, _ = e.run(t, "", "pipeline")
	mustContain(t, out, "Step 1 · Check", "Check sent:          3", "Email sent:            0")

	store := openStore(t, e)
	checks, _ := store.GetBrokerStatusesForStage("default", history.StageCheck)
	removals, _ := store.GetBrokerStatusesForStage("default", history.StageRemove)
	if len(checks) != 3 || len(removals) != 0 {
		t.Fatalf("history has %d check(s) and %d removal request(s), want 3 and 0", len(checks), len(removals))
	}
	all, _ := store.GetAllRequests("default")
	for _, r := range all {
		if r.Template != emailtmpl.CheckPOPIA || r.Stage != history.StageCheck || r.PipelineStatus != history.PipelineCheckSent {
			t.Errorf("row %+v should be a POPIA check at check_sent", r)
		}
	}

	// A check is sent once...
	out, _ = e.run(t, "", "send", "--stage", "check")
	mustContain(t, out, "every selected broker has been sent a check, and none is due a reminder or a re-check")
	// ...unless you ask for another.
	out, _ = e.run(t, "", "send", "--stage", "check", "--broker", "za-one", "--resend")
	mustContain(t, out, "Complete: 1 checks sent")

	// Brokers outside the country get the letter for their own jurisdiction.
	out, _ = e.run(t, "", "send", "--stage", "check", "--broker", "eu-one", "--dry-run")
	mustContain(t, out, "Would send: GDPR Article 15 request")
	out, _ = e.run(t, "", "send", "--stage", "check", "--region", "us", "--dry-run")
	mustContain(t, out, "Would send: Request: please confirm whether you hold")

	// With the default flow, a check doesn't put a broker in the removal
	// cooldown: its removal request still goes out, with the full letter.
	sent := len(rl.Messages())
	out, _ = e.run(t, "", "send", "--broker", "za-two")
	mustContain(t, out, "Complete: 1 sent, 0 failed")
	msgs := rl.Messages()
	if len(msgs) != sent+1 || !strings.Contains(msgs[sent], "GDPR Data Erasure Request") || !strings.Contains(msgs[sent], "1 Test Street") {
		t.Errorf("expected the full removal letter to za-two")
	}

	if _, err := e.run(t, "", "send", "--stage", "maybe"); err == nil || !strings.Contains(err.Error(), "invalid --stage") {
		t.Errorf("bad --stage: %v", err)
	}
}

// Under flow: check_first nothing sends a removal request unless you name the
// broker, a scheduled cycle included.
func TestCheckFirstFlowHoldsRemovalRequests(t *testing.T) {
	rl := smtptest.Start(t)
	e := newCheckEnv(t, checkConfig(rl, "  flow: check_first\n"))

	out, err := e.run(t, "", "send")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "options.flow is check_first", "No broker is Ready for removal yet")
	if len(rl.Recipients()) != 0 {
		t.Fatal("a removal request went out under check_first")
	}

	out, _ = e.run(t, "", "send", "--stage", "check")
	mustContain(t, out, "Complete: 3 checks sent")

	// A reply says za-two holds data (Phase 3 will set this from the reply itself).
	if err := openStore(t, e).UpdatePipelineStatus("default", "za-two", history.PipelineCheckHoldsData); err != nil {
		t.Fatal(err)
	}
	out, _ = e.run(t, "", "send")
	mustContain(t, out, "1 broker(s) are Ready for removal", "za-two", "delistd send --broker za-two")
	if len(rl.Recipients()) != 3 {
		t.Fatal("send without --broker must not send the removal request")
	}

	// A scheduled cycle runs the same send, and holds too.
	t.Setenv("XPC_SERVICE_NAME", "")
	t.Setenv("INVOCATION_ID", "")
	t.Setenv("DELISTD_AUTO_MODE", "serve")
	out, err = e.run(t, "", "auto", "--once")
	if err != nil {
		t.Fatalf("auto: %v\n%s", err, out)
	}
	mustContain(t, out, "options.flow is check_first")
	if len(rl.Recipients()) != 3 {
		t.Fatal("a scheduled cycle sent a removal request under check_first")
	}

	// Naming the broker is the decision.
	out, _ = e.run(t, "", "send", "--broker", "za-two")
	mustContain(t, out, "Complete: 1 sent, 0 failed")
	out, _ = e.run(t, "", "pipeline")
	mustContain(t, out, "Ready for removal:   0", "Email sent:            1", "Check sent:          2")
}

func TestDraftMarkSentAndManualSendForChecks(t *testing.T) {
	rl := smtptest.Start(t)
	e := newCheckEnv(t, checkConfig(rl, ""))

	out, err := e.run(t, "", "draft", "--stage", "check", "za-one")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "To: io@za-one.example", "Subject: POPIA section 23(1)(a) request", "Thandi Testperson",
		"After sending: delistd mark-sent --stage check za-one")
	mustNotLeak(t, "a drafted check", out)

	dir := filepath.Join(t.TempDir(), "drafts")
	out, err = e.run(t, "", "draft", "--stage", "check", "-o", dir)
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "3 .eml file(s)", "1 broker(s) skipped", "mark-sent --stage check <broker-id>")
	eml, err := os.ReadFile(filepath.Join(dir, "za-three.eml"))
	if err != nil || !strings.Contains(string(eml), "POPIA section 23(1)(a)") {
		t.Fatalf("za-three.eml: %v", err)
	}
	mustNotLeak(t, "a drafted .eml check", string(eml))

	out, err = e.run(t, "", "mark-sent", "--stage", "check", "us-one")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Recorded the check as sent (manually)")

	// Manual mode prints the check and records only what you say you sent.
	out, err = e.run(t, "s\nn\nq\n", "send", "--stage", "check", "--manual")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Manual mode", "POPIA section 23(1)(a) request")
	mustNotLeak(t, "a manual-mode check", out)

	all, _ := openStore(t, e).GetAllRequests("default")
	got := map[string]history.Record{}
	for _, r := range all {
		got[r.BrokerID] = r
	}
	if r := got["us-one"]; r.Stage != history.StageCheck || r.SentMethod != "manual" || r.Template != emailtmpl.CheckGeneric {
		t.Errorf("mark-sent --stage check recorded %+v", r)
	}
	if r := got["za-one"]; r.Stage != history.StageCheck || r.SentMethod != "manual" || r.Template != emailtmpl.CheckPOPIA {
		t.Errorf("manual send recorded %+v", r)
	}
	if len(all) != 2 {
		t.Errorf("expected 2 recorded checks, got %d: %+v", len(all), all)
	}
	if len(rl.Recipients()) != 0 {
		t.Error("drafts and manual mode must not send mail")
	}
}
