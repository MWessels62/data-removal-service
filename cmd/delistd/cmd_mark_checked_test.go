package main

import (
	"os"
	"strings"
	"testing"

	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/smtptest"
)

// siteSearchBrokersYAML has two people-search sites (one with a web form
// only) and a marketing broker, which can't be checked by searching it.
const siteSearchBrokersYAML = `brokers:
  - id: peeps
    name: Peeps
    email: privacy@peeps.example
    website: https://www.peeps.example
    opt_out_url: https://www.peeps.example/optout
    region: us
    category: people-search
  - id: formsite
    name: Form Site
    website: https://formsite.example
    opt_out_url: https://formsite.example/remove
    region: us
    category: people-search
  - id: mkt
    name: Marketing Co
    email: privacy@mkt.example
    website: https://mkt.example
    region: us
    category: marketing
`

func newSiteSearchEnv(t *testing.T, rl *smtptest.Relay) *cliEnv {
	t.Helper()
	e := newCLIEnv(t, checkConfig(rl, "  flow: check_first\n"))
	if err := os.WriteFile(e.brokersPath, []byte(siteSearchBrokersYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestMarkCheckedRecordsSearchesAndHandsOffToAdvance(t *testing.T) {
	rl := smtptest.Start(t)
	e := newSiteSearchEnv(t, rl)

	out, err := e.run(t, "", "mark-checked")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "2 people-search sites", "peeps", "https://www.peeps.example", "formsite", "not searched yet")
	if strings.Contains(out, "mkt") {
		t.Errorf("the list shows a marketing broker:\n%s", out)
	}

	out, err = e.run(t, "", "mark-checked", "peeps", "--found", "https://www.peeps.example/name/thandi/1")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Peeps lists you. It is now Ready for removal.", "delistd advance --broker peeps")
	out, err = e.run(t, "", "mark-checked", "formsite", "--found", "https://formsite.example/p/9")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "web form only: https://formsite.example/remove", "delistd mark-sent formsite")

	ready, err := openStore(t, e).ReadyForRemoval("default")
	if err != nil || len(ready) != 2 {
		t.Fatalf("ReadyForRemoval = %v, %v", ready, err)
	}
	if ready[1].BrokerID != "peeps" || ready[1].ListingURL != "https://www.peeps.example/name/thandi/1" || ready[1].SentMethod != history.SentMethodSearch {
		t.Errorf("peeps row = %+v", ready[1])
	}
	if len(rl.Recipients()) != 0 {
		t.Fatal("recording a search sent mail")
	}

	out, err = e.run(t, "", "mark-checked")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Found on")

	// The hand-off: advance names the form-only site as skipped, and sends
	// the full letter to the one with an email.
	out, err = e.run(t, "", "advance", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Peeps (peeps) → privacy@peeps.example", "Form Site (formsite) → no email on file")
	if _, err = e.run(t, "", "advance", "--yes", "--broker", "peeps"); err != nil {
		t.Fatal(err)
	}
	if got := rl.Recipients(); len(got) != 1 || got[0] != "privacy@peeps.example" {
		t.Fatalf("advance sent to %v", got)
	}
	if !strings.Contains(rl.Messages()[0], "1 Test Street") {
		t.Error("the removal letter after a search should be the full letter")
	}
}

func TestMarkCheckedNotFoundAndBlocked(t *testing.T) {
	e := newSiteSearchEnv(t, smtptest.Start(t))
	if _, err := e.run(t, "", "mark-checked", "peeps", "--not-found"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.run(t, "", "mark-checked", "formsite", "--blocked"); err != nil {
		t.Fatal(err)
	}
	latest, err := openStore(t, e).LatestRequests("default")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]history.PipelineStatus{}
	for _, r := range latest {
		got[r.BrokerID] = r.PipelineStatus
	}
	if got["peeps"] != history.PipelineCheckNotFound || got["formsite"] != history.PipelineCheckNeedsYou {
		t.Errorf("statuses = %v", got)
	}
	out, err := e.run(t, "", "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Check needs you:     1", "Not found:           1")
}

func TestMarkCheckedRefusesBadInput(t *testing.T) {
	e := newSiteSearchEnv(t, smtptest.Start(t))
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no result":            {[]string{"peeps"}, "say what the search showed"},
		"result, no broker":    {[]string{"--not-found"}, "name the broker"},
		"unknown broker":       {[]string{"nobody", "--blocked"}, `no broker with id "nobody"`},
		"not a search site":    {[]string{"mkt", "--not-found"}, "isn't a people-search site"},
		"link on another site": {[]string{"peeps", "--found", "https://evil.example/peeps"}, "not on Peeps's site"},
		"not a web link":       {[]string{"peeps", "--found", "www.peeps.example/p"}, "full web address"},
		"two found at once":    {[]string{"peeps", "formsite", "--found", "https://www.peeps.example/p"}, "one broker at a time"},
		"two results":          {[]string{"peeps", "--not-found", "--blocked"}, "none of the others can be"},
	} {
		if _, err := e.run(t, "", append([]string{"mark-checked"}, c.args...)...); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error = %v, want %q", name, err, c.want)
		}
	}
	all, err := openStore(t, e).GetAllRequests("default")
	if err != nil || len(all) != 0 {
		t.Errorf("refused input still recorded %d rows (%v)", len(all), err)
	}
}
