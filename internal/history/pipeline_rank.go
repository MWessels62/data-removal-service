package history

import "fmt"

// pipelineRank orders stages so automated writers only move a request forward (a
// late "awaiting response" can't undo a confirmation). People use OverridePipelineStatus.
var pipelineRank = map[PipelineStatus]int{
	PipelineEmailSent:            1,
	PipelineAwaitingResponse:     2,
	PipelineFormRequired:         3,
	PipelineAwaitingCaptcha:      4,
	PipelineCaptchaSolved:        5,
	PipelineFormFilled:           6,
	PipelineAwaitingConfirmation: 7,
	PipelineRejected:             8,
	PipelineNoData:               8,
	PipelineFailed:               8,
	PipelineConfirmed:            9,

	// The check step has its own row (see Stage), so these only ever compete
	// with each other and with no_data_held / rejected on that row; their
	// numbers never meet a removal row's.
	PipelineCheckSent:      1,
	PipelineCheckNeedsYou:  3,
	PipelineCheckHoldsData: 8,
	PipelineCheckNotFound:  8,
}

// rankCase is the SQL form of pipelineRank for the status already stored.
var rankCase = func() string {
	s := "CASE pipeline_status"
	for status, rank := range pipelineRank {
		s += fmt.Sprintf(" WHEN '%s' THEN %d", status, rank)
	}
	return s + " ELSE 0 END"
}()

// UpdatePipelineStatus moves the latest request forward only; earlier or unknown stages are ignored.
func (s *Store) UpdatePipelineStatus(profileID, brokerID string, status PipelineStatus) error {
	return s.setPipelineStatus(profileID, brokerID, status, true, "")
}

// UpdatePipelineStatusForStage is UpdatePipelineStatus for the latest row of
// one step, so a reply to a check moves the check even when a removal request
// has gone out since.
func (s *Store) UpdatePipelineStatusForStage(profileID, brokerID string, stage Stage, status PipelineStatus) error {
	if stage == "" {
		stage = StageRemove
	}
	return s.setPipelineStatusIn(profileID, brokerID, stage, status, true, "")
}

// UpdatePipelineStatusBy records which agent client moved the stage, so the
// export can say who did it.
func (s *Store) UpdatePipelineStatusBy(profileID, brokerID string, status PipelineStatus, actor string) error {
	return s.setPipelineStatus(profileID, brokerID, status, true, actor)
}

// OverridePipelineStatusForStage is OverridePipelineStatus for the latest row
// of one step: a person accepting a reviewed reply moves the request it
// answered, a check or a removal request.
func (s *Store) OverridePipelineStatusForStage(profileID, brokerID string, stage Stage, status PipelineStatus) error {
	if stage == "" {
		stage = StageRemove
	}
	return s.setPipelineStatusIn(profileID, brokerID, stage, status, false, "human")
}

// OverridePipelineStatus is for a person's explicit decision in the UI.
func (s *Store) OverridePipelineStatus(profileID, brokerID string, status PipelineStatus) error {
	return s.setPipelineStatus(profileID, brokerID, status, false, "human")
}

func (s *Store) setPipelineStatus(profileID, brokerID string, status PipelineStatus, forwardOnly bool, actor string) error {
	return s.setPipelineStatusIn(profileID, brokerID, "", status, forwardOnly, actor)
}

// setPipelineStatusIn updates the latest row, or the latest row of stage when
// one is given.
func (s *Store) setPipelineStatusIn(profileID, brokerID string, stage Stage, status PipelineStatus, forwardOnly bool, actor string) error {
	profileID = normalizeProfileID(profileID)
	guard, stageCond := "", ""
	args := []any{status, actor, profileID, brokerID, profileID, brokerID}
	if stage != "" {
		stageCond = " AND stage = ?"
		args = append(args, string(stage))
	}
	if forwardOnly {
		guard = fmt.Sprintf(" AND ? >= (%s)", rankCase)
		args = append(args, pipelineRank[status])
	}
	query := `UPDATE removal_requests SET pipeline_status = ?, pipeline_actor = ? WHERE profile_id = ? AND broker_id = ? AND id = (
		SELECT id FROM removal_requests WHERE profile_id = ? AND broker_id = ?` + stageCond + ` ORDER BY sent_at DESC LIMIT 1
	)` + guard
	if _, err := s.db.Exec(query, args...); err != nil {
		return fmt.Errorf("failed to update pipeline status: %w", err)
	}
	return nil
}
