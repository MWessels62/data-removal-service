package history

import (
	"sort"
	"time"
)

// DueKind is what a broker's check step is waiting for.
type DueKind string

const (
	// DueReminder: a check has gone unanswered past the silence window and
	// has had no reminder yet. One reminder goes out, then it waits for you.
	DueReminder DueKind = "reminder"
	// DueRecheck: the broker said it holds nothing, or a check found nothing,
	// long enough ago that it is worth asking again by letter.
	DueRecheck DueKind = "recheck"
	// DueResearch: like DueRecheck for a site you searched yourself: search it
	// again. Nothing can be sent for it.
	DueResearch DueKind = "research"
)

// Due is one broker's due item.
type Due struct {
	BrokerID, BrokerName string
	Kind                 DueKind
	// Since is when the request it follows up was sent: the unanswered check
	// for a reminder, the request whose outcome is being re-checked otherwise.
	Since time.Time
}

// DueSettings are the config values due items depend on. Zero values take
// the defaults (30, 90 and 180 days).
type DueSettings struct {
	SilenceDays, NotFoundDays, NoDataDays int
	Reminders                             bool
}

func days(n, def int) time.Duration {
	if n <= 0 {
		n = def
	}
	return time.Duration(n) * 24 * time.Hour
}

// unansweredCheck is a check letter that went out and has had no answer: it
// still has the status it was sent with.
func unansweredCheck(r Record) bool {
	return r.Stage == StageCheck && r.SentMethod != SentMethodSearch && r.Status == StatusSent &&
		(r.PipelineStatus == "" || r.PipelineStatus == PipelineCheckSent)
}

// DueChecks lists the follow-ups each broker's latest request calls for. It
// reads the history only, so the CLI, the web UI and a scheduled run agree.
//
//   - Reminder: the latest request is a check letter unanswered past the
//     silence window, and it is the only unanswered check in a row (a
//     reminder already sent is a second one, so it waits for you).
//   - Re-check: the latest request ended "no data held" more than no_data
//     days ago, or a check ended "not found" more than not_found days ago.
//     A site you searched yourself is due a new search instead.
//
// Ages run from when that request was sent.
func DueChecks(all []Record, set DueSettings, now time.Time) []Due {
	byBroker := map[string][]Record{}
	var order []string
	for _, r := range all {
		if _, ok := byBroker[r.BrokerID]; !ok {
			order = append(order, r.BrokerID)
		}
		byBroker[r.BrokerID] = append(byBroker[r.BrokerID], r)
	}
	var due []Due
	for _, id := range order {
		rows := byBroker[id]
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].SentAt.Before(rows[j].SentAt) })
		// Failed sends are retried by send's own filter; they don't change
		// what the broker is waiting for.
		var sent []Record
		for _, r := range rows {
			if r.Status != StatusFailed {
				sent = append(sent, r)
			}
		}
		if len(sent) == 0 {
			continue
		}
		last := sent[len(sent)-1]
		age := now.Sub(last.SentAt)
		d := Due{BrokerID: id, BrokerName: last.BrokerName, Since: last.SentAt}
		switch {
		case unansweredCheck(last):
			run := 0
			for i := len(sent) - 1; i >= 0 && unansweredCheck(sent[i]); i-- {
				run++
			}
			if set.Reminders && run == 1 && age > days(set.SilenceDays, DefaultCheckSilenceDays) {
				d.Kind = DueReminder
			}
		case last.PipelineStatus == PipelineCheckNotFound && age > days(set.NotFoundDays, 90),
			last.PipelineStatus == PipelineNoData && age > days(set.NoDataDays, 180):
			d.Kind = DueRecheck
			if last.SentMethod == SentMethodSearch {
				d.Kind = DueResearch
			}
		}
		if d.Kind != "" {
			due = append(due, d)
		}
	}
	sort.Slice(due, func(i, j int) bool { return due[i].BrokerID < due[j].BrokerID })
	return due
}

// DueChecks is the package function over one profile's history.
func (s *Store) DueChecks(profileID string, set DueSettings, now time.Time) ([]Due, error) {
	all, err := s.GetAllRequests(profileID)
	if err != nil {
		return nil, err
	}
	return DueChecks(all, set, now), nil
}

// DueByBroker indexes due items by broker ID.
func DueByBroker(due []Due) map[string]Due {
	m := make(map[string]Due, len(due))
	for _, d := range due {
		m[d.BrokerID] = d
	}
	return m
}
