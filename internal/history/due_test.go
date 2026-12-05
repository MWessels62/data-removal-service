package history

import (
	"testing"
	"time"
)

func dueKinds(due []Due) map[string]DueKind {
	m := map[string]DueKind{}
	for _, d := range due {
		m[d.BrokerID] = d.Kind
	}
	return m
}

func TestDueChecks(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	ago := func(days int) time.Time { return now.AddDate(0, 0, -days) }
	check := func(id string, days int, status PipelineStatus) Record {
		return Record{BrokerID: id, BrokerName: id, Stage: StageCheck, SentMethod: "smtp", Status: StatusSent, SentAt: ago(days), PipelineStatus: status}
	}
	removal := func(id string, days int, status PipelineStatus) Record {
		return Record{BrokerID: id, BrokerName: id, Stage: StageRemove, SentMethod: "smtp", Status: StatusSent, SentAt: ago(days), PipelineStatus: status}
	}
	failed := check("x", 0, PipelineCheckSent)
	failed.Status = StatusFailed

	all := []Record{
		check("silent-31", 31, PipelineCheckSent),                                          // reminder due
		check("silent-29", 29, PipelineCheckSent),                                          // not yet
		check("reminded", 70, PipelineCheckSent), check("reminded", 35, PipelineCheckSent), // already had its reminder
		check("failed-after", 40, PipelineCheckSent), func() Record { f := failed; f.BrokerID = "failed-after"; return f }(),
		check("answered", 100, PipelineCheckHoldsData),
		check("no-data-check", 181, PipelineNoData),
		check("no-data-young", 170, PipelineNoData),
		removal("no-data-removal", 200, PipelineNoData), // e.g. a removal request the broker said it had nothing for
		removal("awaiting", 200, PipelineAwaitingResponse),
		*SearchRecord("", "searched-none", "searched-none", "", SearchNotFound, "", ago(91)),
		*SearchRecord("", "searched-recent", "searched-recent", "", SearchNotFound, "", ago(10)),
		*SearchRecord("", "searched-found", "searched-found", "", SearchFound, "https://a.example/p", ago(300)),
		check("answered-then-new", 400, PipelineNoData), check("answered-then-new", 40, PipelineCheckSent), // a re-check unanswered: reminder
	}
	got := dueKinds(DueChecks(all, DueSettings{Reminders: true}, now))
	want := map[string]DueKind{
		"silent-31":         DueReminder,
		"failed-after":      DueReminder,
		"no-data-check":     DueRecheck,
		"no-data-removal":   DueRecheck,
		"searched-none":     DueResearch,
		"answered-then-new": DueReminder,
	}
	for id, k := range want {
		if got[id] != k {
			t.Errorf("%s: due %q, want %q", id, got[id], k)
		}
	}
	for id, k := range got {
		if _, ok := want[id]; !ok {
			t.Errorf("%s: due %q, want nothing", id, k)
		}
	}

	// The reminder follows up the check that went unanswered.
	for _, d := range DueChecks(all, DueSettings{Reminders: true}, now) {
		if d.BrokerID == "silent-31" && !d.Since.Equal(ago(31)) {
			t.Errorf("reminder Since = %v", d.Since)
		}
	}

	// check_reminder: never, and the windows follow the settings.
	got = dueKinds(DueChecks(all, DueSettings{SilenceDays: 10, NotFoundDays: 5, NoDataDays: 365}, now))
	if got["silent-31"] != "" || got["searched-recent"] != DueResearch || got["no-data-check"] != "" {
		t.Errorf("with settings: %v", got)
	}
}
