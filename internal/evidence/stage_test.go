package evidence

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	emailtmpl "github.com/drumandbytes/delistd/internal/template"
)

// lawEngine returns an engine whose custom template says it invokes law.
func lawEngine(t *testing.T, law string) *emailtmpl.Engine {
	t.Helper()
	engine := testEngine(t)
	cfg := &config.Config{Options: config.Options{
		CustomTemplate:    "Subject: A request\n\nHello {{.BrokerName}}, from {{.FullName}}.",
		CustomTemplateLaw: law,
	}}
	if err := engine.UseConfig(cfg); err != nil {
		t.Fatal(err)
	}
	return engine
}

func TestLegalBasisForRequestByStageAndLaw(t *testing.T) {
	for _, c := range []struct {
		stage         history.Stage
		tmpl, law     string
		want, notWant string
	}{
		{history.StageRemove, "gdpr", "", "Article 17", ""},
		{history.StageRemove, "ccpa", "", "1798.105", ""},
		{history.StageRemove, "custom", "", "Multiple privacy laws", "POPIA"},
		{history.StageRemove, "custom", "popia", "Regulation 3.6", "Multiple privacy laws"},
		{history.StageRemove, "custom", "gdpr", "Article 17", "POPIA"},
		{history.StageCheck, "custom", "popia", "section 23(1)(a)", "Article"},
		{history.StageCheck, "custom", "gdpr", "Article 15", "Article 17"},
		{history.StageCheck, "custom", "", "confirm whether", "Multiple privacy laws"},
		{history.StageCheck, "generic", "", "confirm whether", ""},
	} {
		got := legalBasisForRequest(c.stage, c.tmpl, c.law)
		if !strings.Contains(got, c.want) || (c.notWant != "" && strings.Contains(got, c.notWant)) {
			t.Errorf("legalBasisForRequest(%s, %s, %q) = %q, want it to mention %q and not %q", c.stage, c.tmpl, c.law, got, c.want, c.notWant)
		}
	}
}

func TestCustomLetterIsCitedAndTimedByItsLaw(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	sent := now.AddDate(0, 0, -5)
	requests := []history.Record{{BrokerID: "acme", Template: "custom", Status: history.StatusSent, SentAt: sent}}

	rep := Build(testProfile(), requests, nil, testBrokerDB(), lawEngine(t, "popia"), time.Time{}, now)
	acme := findBroker(t, rep, "acme")
	if !strings.Contains(acme.Requests[0].LegalBasis, "POPIA section 24") {
		t.Errorf("a POPIA letter should be cited as POPIA, got %q", acme.Requests[0].LegalBasis)
	}
	if want := sent.AddDate(0, 0, 30); acme.DeadlineDate == nil || !acme.DeadlineDate.Equal(want) {
		t.Errorf("deadline = %v, want 30 days (Regulation 3.6): %v", acme.DeadlineDate, want)
	}

	rep = Build(testProfile(), requests, nil, testBrokerDB(), lawEngine(t, "gdpr"), time.Time{}, now)
	if want := sent.AddDate(0, 1, 0); !findBroker(t, rep, "acme").DeadlineDate.Equal(want) {
		t.Errorf("a custom GDPR letter should get GDPR's one-month deadline, got %v", findBroker(t, rep, "acme").DeadlineDate)
	}

	// With no law named, nothing changes from before.
	rep = Build(testProfile(), requests, nil, testBrokerDB(), lawEngine(t, ""), time.Time{}, now)
	if !strings.Contains(findBroker(t, rep, "acme").Requests[0].LegalBasis, "Multiple privacy laws") {
		t.Error("an unspecified custom template should keep the generic wording")
	}
}

func TestCheckAndRemovalAreJudgedOnTheirOwnReplies(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	days := func(n int) time.Time { return now.AddDate(0, 0, -n) }
	check := func(id string, ago int) history.Record {
		return history.Record{BrokerID: id, BrokerName: id, Template: "custom", Stage: history.StageCheck, Status: history.StatusSent, SentAt: days(ago)}
	}
	remove := func(id string, ago int) history.Record {
		return history.Record{BrokerID: id, BrokerName: id, Template: "custom", Stage: history.StageRemove, Status: history.StatusSent, SentAt: days(ago)}
	}
	reply := func(id, typ string, ago int) history.BrokerResponse {
		return history.BrokerResponse{BrokerID: id, ResponseType: typ, ReceivedAt: days(ago), Confidence: 0.9}
	}
	requests := []history.Record{
		// answered check, removal still inside its 30 days
		check("answered", 60), remove("answered", 10),
		// check only, never answered
		check("silent", 40),
		// both steps unanswered
		check("both", 60), remove("both", 40),
		// the only reply came after the removal went out, so it answers the removal, not the check
		check("late", 60), remove("late", 40),
	}
	responses := []history.BrokerResponse{
		reply("answered", "form_required", 45),
		reply("late", "rejected", 35),
	}
	rep := Build(testProfile(), requests, responses, testBrokerDB(), lawEngine(t, "popia"), time.Time{}, now)

	type want struct{ checkPast, removePast, hasRemoveDeadline bool }
	for id, w := range map[string]want{
		"answered": {false, false, true},
		"silent":   {true, false, false},
		"both":     {true, true, true},
		"late":     {true, false, true},
	} {
		b := findBroker(t, rep, id)
		if b.CheckPastDeadline != w.checkPast || b.PastDeadline != w.removePast || (b.DeadlineDate != nil) != w.hasRemoveDeadline {
			t.Errorf("%s: checkPast=%v removePast=%v removeDeadline=%v, want %+v", id, b.CheckPastDeadline, b.PastDeadline, b.DeadlineDate, w)
		}
		if b.CheckDeadlineDate == nil {
			t.Errorf("%s: a check was sent, so it has a due date", id)
		}
	}
	// The check's own due date runs from the first check, not from the removal.
	if got, want := *findBroker(t, rep, "both").CheckDeadlineDate, days(60).AddDate(0, 0, 30); !got.Equal(want) {
		t.Errorf("check due date = %v, want %v", got, want)
	}
	if got, want := *findBroker(t, rep, "both").DeadlineDate, days(40).AddDate(0, 0, 30); !got.Equal(want) {
		t.Errorf("removal deadline = %v, want %v (from the removal request, not the check)", got, want)
	}
	if len(rep.Summary.PastDeadline) != 1 || rep.Summary.PastDeadline[0] != "both" {
		t.Errorf("only 'both' is past its removal deadline, got %v", rep.Summary.PastDeadline)
	}
	if len(rep.Summary.CheckPastDeadline) != 3 { // silent, both and late
		t.Errorf("three checks went unanswered, got %v", rep.Summary.CheckPastDeadline)
	}
}

func TestRequestsCarryTheirStageInJSON(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	requests := []history.Record{
		{BrokerID: "acme", Template: "custom", Stage: history.StageCheck, Status: history.StatusSent, SentAt: now.AddDate(0, 0, -3)},
		{BrokerID: "acme", Template: "custom", Stage: history.StageRemove, Status: history.StatusSent, SentAt: now.AddDate(0, 0, -1)},
		{BrokerID: "globex", Template: "gdpr", Status: history.StatusSent, SentAt: now.AddDate(0, 0, -1)}, // no stage at all
	}
	rep := Build(testProfile(), requests, nil, testBrokerDB(), lawEngine(t, "popia"), time.Time{}, now)
	acme := findBroker(t, rep, "acme")
	if acme.Requests[0].Stage != "check" || acme.Requests[1].Stage != "remove" {
		t.Errorf("stages = %q, %q", acme.Requests[0].Stage, acme.Requests[1].Stage)
	}
	if findBroker(t, rep, "globex").Requests[0].Stage != "remove" {
		t.Error("a row with no stage is a removal request")
	}

	// A report with no check rows has none of the new fields, so existing readers see what they always did.
	plain := Build(testProfile(), requests[2:], nil, testBrokerDB(), testEngine(t), time.Time{}, now)
	raw, err := json.Marshal(plain)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"check_deadline_date", "check_past_deadline"} {
		if strings.Contains(string(raw), field) {
			t.Errorf("%q should be absent when there are no check rows", field)
		}
	}
}

func TestRenderHTMLShowsTheCheckStep(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	requests := []history.Record{
		{BrokerID: "acme", BrokerName: "Acme Data", Template: "custom", Stage: history.StageCheck, Status: history.StatusSent, SentAt: now.AddDate(0, 0, -40)},
	}
	rep := Build(testProfile(), requests, nil, testBrokerDB(), lawEngine(t, "popia"), time.Time{}, now)
	html, err := RenderHTML(rep)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Check request sent", "Check reply due", "no substantive reply", "Check unanswered past its due date", "POPIA section 23(1)(a)"} {
		if !strings.Contains(string(html), want) {
			t.Errorf("HTML report is missing %q", want)
		}
	}
	// And a report with no checks reads exactly as before.
	plain, _ := RenderHTML(Build(testProfile(), []history.Record{{BrokerID: "acme", Template: "gdpr", Status: history.StatusSent, SentAt: now}}, nil, testBrokerDB(), testEngine(t), time.Time{}, now))
	for _, absent := range []string{"Check request sent", "Check reply due", "Check unanswered"} {
		if strings.Contains(string(plain), absent) {
			t.Errorf("a report with no checks should not mention %q", absent)
		}
	}
}
