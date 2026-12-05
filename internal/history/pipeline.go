package history

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ActionItems feeds the action rows and counters on both web pages. A form that
// has a task shows once; reviews stand alone and aren't limited to type "unknown".
type ActionItems struct {
	Forms   []FormWithStatus
	Tasks   []PendingTask
	Reviews []BrokerResponse
	// Checks are brokers whose check needs a decision: Ready for removal, or
	// Check needs you. They come from the pipeline status, so they clear
	// themselves once the broker moves on.
	Checks []Record
}

func (a ActionItems) Total() int { return len(a.Forms) + len(a.Tasks) + len(a.Reviews) + len(a.Checks) }

func (a ActionItems) NeedsReview() int {
	n := len(a.Reviews)
	for _, t := range a.Tasks {
		if t.NeedsReview() {
			n++
		}
	}
	return n
}

func (a ActionItems) FormsToFill() int {
	n := len(a.Forms)
	for _, t := range a.Tasks {
		if t.TaskType == TaskManualForm && !t.NeedsReview() {
			n++
		}
	}
	return n
}

// NeedsReview: review tasks, plus automation outcomes the agent couldn't settle
// (they stay pending until a person looks).
func (t PendingTask) NeedsReview() bool {
	return t.TaskType == TaskReview || t.ReviewReason != ""
}

// ActorLabel names the AI agent that recorded a task. Tasks you made are unlabelled.
func (t PendingTask) ActorLabel() string {
	if name, ok := strings.CutPrefix(t.Actor, "mcp:"); ok {
		if name == "" {
			return "Recorded by an AI agent"
		}
		return "Recorded by an AI agent (" + name + ")"
	}
	return ""
}

func (s *Store) GetActionItems(profileID string) (ActionItems, error) {
	var a ActionItems
	forms, err := s.GetFormsWithStatus(profileID)
	if err != nil {
		return a, err
	}
	a.Tasks, err = s.GetPendingTasks(profileID, "", "pending")
	if err != nil {
		return a, err
	}
	withTask := make(map[string]bool)
	for _, t := range a.Tasks {
		if t.TaskType == TaskManualForm || t.TaskType == TaskCaptcha {
			withTask[t.BrokerID] = true
		}
	}
	for _, f := range forms {
		if f.Status == "pending" && !withTask[f.BrokerID] {
			a.Forms = append(a.Forms, f)
		}
	}
	a.Reviews, err = s.GetBrokerResponses(profileID, "", true, -1)
	if err != nil {
		return a, err
	}
	latest, err := s.LatestRequests(profileID)
	if err != nil {
		return a, err
	}
	formFor := map[string]bool{}
	for _, f := range a.Forms {
		formFor[f.BrokerID] = true
	}
	for _, r := range latest {
		if r.Stage == StageCheck && !formFor[r.BrokerID] &&
			(r.PipelineStatus == PipelineCheckHoldsData || r.PipelineStatus == PipelineCheckNeedsYou) {
			a.Checks = append(a.Checks, r)
		}
	}
	return a, nil
}

// StageForReply is the step a reply answers: the newest request sent at or
// before it arrived (the newest request of all if none was). Times are
// compared in Go, as resolveNoData does, because stored timestamps vary.
func (s *Store) StageForReply(profileID, brokerID string, receivedAt time.Time) (Stage, error) {
	rows, err := s.db.Query(`SELECT id, sent_at, stage FROM removal_requests WHERE profile_id = ? AND broker_id = ?`, normalizeProfileID(profileID), brokerID)
	if err != nil {
		return StageRemove, err
	}
	defer func() { _ = rows.Close() }()
	type row struct {
		id    int64
		sent  time.Time
		stage Stage
	}
	var before, newest *row
	for rows.Next() {
		var r row
		var sent sql.NullTime
		var stage sql.NullString
		if err := rows.Scan(&r.id, &sent, &stage); err != nil {
			return StageRemove, err
		}
		r.sent, r.stage = sent.Time, stageOrDefault(stage)
		later := func(cur *row) bool {
			return cur == nil || r.sent.After(cur.sent) || (r.sent.Equal(cur.sent) && r.id > cur.id)
		}
		if later(newest) {
			c := r
			newest = &c
		}
		if !receivedAt.IsZero() && !r.sent.After(receivedAt) && later(before) {
			c := r
			before = &c
		}
	}
	if err := rows.Err(); err != nil {
		return StageRemove, err
	}
	switch {
	case before != nil:
		return before.stage, nil
	case newest != nil:
		return newest.stage, nil
	}
	return StageRemove, nil
}

// ResponseQuery searches the entire active profile before applying pagination.
type ResponseQuery struct {
	Type        string
	NeedsReview bool
	Search      string
	Limit       int
	Offset      int
}

func responseWhere(profileID string, q ResponseQuery) (string, []any) {
	where := "profile_id = ?"
	args := []any{normalizeProfileID(profileID)}
	if q.Type != "" {
		where += " AND response_type = ?"
		args = append(args, q.Type)
	}
	if q.NeedsReview {
		where += " AND needs_review = 1"
	}
	if search := strings.TrimSpace(q.Search); search != "" {
		// Match Unicode case-insensitively, with %, _ and backslashes treated literally.
		where += ` AND (eraser_contains(broker_name, ?) OR eraser_contains(broker_id, ?) OR
			eraser_contains(email_from, ?) OR eraser_contains(email_subject, ?) OR eraser_contains(email_body, ?))`
		for range 5 {
			args = append(args, search)
		}
	}
	return where, args
}

func (s *Store) QueryBrokerResponses(profileID string, q ResponseQuery) ([]BrokerResponse, int, error) {
	where, args := responseWhere(profileID, q)
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM broker_responses WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.queryBrokerResponses(`SELECT `+brokerResponseCols+` FROM broker_responses WHERE `+where+` ORDER BY received_at DESC, id DESC LIMIT ? OFFSET ?`, append(args, q.Limit, q.Offset)...)
	return rows, total, err
}

// MatchingResponseIDs lets action searches include a form/review's underlying
// email text without loading every body into the web response.
func (s *Store) MatchingResponseIDs(profileID, search string) (map[int64]bool, error) {
	where, args := responseWhere(profileID, ResponseQuery{Search: search})
	rows, err := s.db.Query(`SELECT id FROM broker_responses WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ids := make(map[int64]bool)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = true
	}
	return ids, rows.Err()
}

// ReadyForRemoval lists the brokers on the "Ready for Removal" card: their
// latest request is a check that found they hold data, and no removal request
// has gone out since.
func (s *Store) ReadyForRemoval(profileID string) ([]Record, error) {
	latest, err := s.LatestRequests(profileID)
	if err != nil {
		return nil, err
	}
	var ready []Record
	for _, r := range latest {
		if r.Stage == StageCheck && r.PipelineStatus == PipelineCheckHoldsData {
			ready = append(ready, r)
		}
	}
	sort.Slice(ready, func(i, j int) bool { return ready[i].BrokerID < ready[j].BrokerID })
	return ready, nil
}

// LatestRequests uses the same most-recent-send ordering as status updates.
// Historical sends do not inflate stage counters or their drill-down lists.
// The latest row is taken across both steps, so a broker whose check is
// followed by a removal request is counted only under the removal's status.
func (s *Store) LatestRequests(profileID string) ([]Record, error) {
	all, err := s.GetAllRequests(profileID)
	if err != nil {
		return nil, fmt.Errorf("latest pipeline requests: %w", err)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].SentAt.Equal(all[j].SentAt) {
			return all[i].ID < all[j].ID
		}
		return all[i].SentAt.Before(all[j].SentAt)
	})
	seen := make(map[string]bool)
	var latest []Record
	for i := len(all) - 1; i >= 0; i-- {
		r := all[i]
		if seen[r.BrokerID] {
			continue
		}
		seen[r.BrokerID] = true
		if r.PipelineStatus == "" {
			r.PipelineStatus = PipelineEmailSent
			if r.Stage == StageCheck {
				r.PipelineStatus = PipelineCheckSent
			}
		}
		// A check nobody has answered for long enough shows as "No reply". It is
		// derived here and never stored, so it needs no scheduler and clears
		// itself the moment a reply moves the row on.
		if r.Stage == StageCheck && r.PipelineStatus == PipelineCheckSent && r.Status == StatusSent &&
			!r.SentAt.IsZero() && time.Since(r.SentAt) > s.checkSilence() {
			r.PipelineStatus = PipelineCheckNoReply
		}
		latest = append(latest, r)
	}
	return latest, nil
}
