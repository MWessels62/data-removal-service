package evidence

import (
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
	emailtmpl "github.com/drumandbytes/delistd/internal/template"
)

// A check sent while the one before it was unanswered is rebuilt as the
// reminder it was; a minimal removal letter is rebuilt with name and email.
func TestExportRebuildsRemindersAndMinimalLetters(t *testing.T) {
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	first := now.AddDate(0, 0, -45)
	requests := []history.Record{
		{BrokerID: "acme", Template: emailtmpl.CheckGeneric, Status: history.StatusSent, SentAt: first, Stage: history.StageCheck, PipelineStatus: history.PipelineCheckSent},
		{BrokerID: "acme", Template: emailtmpl.CheckGeneric, Status: history.StatusSent, SentAt: now.AddDate(0, 0, -10), Stage: history.StageCheck, PipelineStatus: history.PipelineCheckSent},
		{BrokerID: "globex", Template: "gdpr", Status: history.StatusSent, SentAt: now.AddDate(0, 0, -3), Stage: history.StageRemove, MinimalProfile: true},
	}
	rep := Build(testProfile(), requests, nil, testBrokerDB(), testEngine(t), time.Time{}, now)

	acme := findBroker(t, rep, "acme")
	if acme.Requests[0].Reminder || !acme.Requests[1].Reminder {
		t.Errorf("reminder flags = %v, %v", acme.Requests[0].Reminder, acme.Requests[1].Reminder)
	}
	if r := acme.Requests[1]; !strings.HasPrefix(r.RenderedSubject, "Reminder: ") || !strings.Contains(r.RenderedBody, first.Format("2 January 2006")) {
		t.Errorf("reminder rebuilt as %q:\n%s", r.RenderedSubject, r.RenderedBody)
	}
	// The check's reply is still due from the first check.
	if acme.CheckDeadlineDate == nil || !acme.CheckDeadlineDate.After(first) || acme.CheckDeadlineDate.After(first.AddDate(0, 2, 0)) {
		t.Errorf("check deadline = %v", acme.CheckDeadlineDate)
	}

	globex := findBroker(t, rep, "globex")
	r := globex.Requests[0]
	if !r.Minimal || !strings.Contains(r.RenderedBody, "jane@example.com") || strings.Contains(r.RenderedBody, "1 Main St") || strings.Contains(r.RenderedBody, "1990-01-01") {
		t.Errorf("minimal letter rebuilt as:\n%s", r.RenderedBody)
	}
	html, err := RenderHTML(rep)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Check reminder sent", "(name and email only)"} {
		if !strings.Contains(string(html), want) {
			t.Errorf("HTML is missing %q", want)
		}
	}
}
