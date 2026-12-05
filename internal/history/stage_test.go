package history

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestMigrationMakesExistingRowsRemovalRequests(t *testing.T) {
	// A database from before the check step has no stage column. Opening it
	// must add one and treat every existing row as a removal request.
	dbPath := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE removal_requests (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			profile_id TEXT NOT NULL DEFAULT 'default',
			broker_id TEXT NOT NULL,
			broker_name TEXT NOT NULL,
			email TEXT NOT NULL,
			template TEXT NOT NULL,
			status TEXT NOT NULL,
			message_id TEXT,
			error TEXT,
			sent_at DATETIME,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			pipeline_status TEXT DEFAULT 'email_sent',
			pipeline_actor TEXT NOT NULL DEFAULT '',
			sent_method TEXT DEFAULT 'smtp'
		)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO removal_requests (broker_id, broker_name, email, template, status, sent_at)
		VALUES ('old-broker', 'Old Broker', 'old@example.com', 'gdpr', 'sent', ?)`, time.Now()); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	s, err := NewStore(dbPath)
	if err != nil {
		t.Fatalf("NewStore on an old database: %v", err)
	}
	defer func() { _ = s.Close() }()
	// Reopening must not fail on the column that now exists.
	if err := s.migrate(); err != nil {
		t.Fatalf("second migrate: %v", err)
	}

	all, err := s.GetAllRequests(DefaultProfileID)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || all[0].Stage != StageRemove || all[0].PipelineStatus != PipelineEmailSent {
		t.Fatalf("old row should read back as a removal request still at email_sent, got %+v", all)
	}
	recent, err := s.GetRecentRequests(DefaultProfileID, 10)
	if err != nil || len(recent) != 1 || recent[0].Stage != StageRemove {
		t.Fatalf("GetRecentRequests stage: %v %+v", err, recent)
	}
}

func TestAddDefaultsStageAndStartingStatus(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	for _, r := range []*Record{
		{BrokerID: "plain", BrokerName: "Plain", Status: StatusSent, SentAt: now},
		// A removal row never names its own status; Add has always left it to the default.
		{BrokerID: "ignored", BrokerName: "Ignored", Status: StatusSent, SentAt: now, PipelineStatus: PipelineConfirmed},
		{BrokerID: "check", BrokerName: "Check", Status: StatusSent, SentAt: now, Stage: StageCheck},
		{BrokerID: "check-explicit", BrokerName: "Explicit", Status: StatusSent, SentAt: now, Stage: StageCheck, PipelineStatus: PipelineCheckHoldsData},
	} {
		if err := s.Add(r); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.GetAllRequests(DefaultProfileID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Record{}
	for _, r := range all {
		got[r.BrokerID] = r
	}
	for id, want := range map[string]struct {
		stage  Stage
		status PipelineStatus
	}{
		"plain":          {StageRemove, PipelineEmailSent},
		"ignored":        {StageRemove, PipelineEmailSent},
		"check":          {StageCheck, PipelineCheckSent},
		"check-explicit": {StageCheck, PipelineCheckHoldsData},
	} {
		if got[id].Stage != want.stage || got[id].PipelineStatus != want.status {
			t.Errorf("%s: stage=%q status=%q, want %q / %q", id, got[id].Stage, got[id].PipelineStatus, want.stage, want.status)
		}
	}
}

func TestLatestRequestsCountsABrokerOnceAcrossSteps(t *testing.T) {
	s := newTestStore(t)
	if err := s.Add(&Record{BrokerID: "acme", BrokerName: "Acme", Status: StatusSent, SentAt: time.Now().Add(-48 * time.Hour), Stage: StageCheck}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePipelineStatus(DefaultProfileID, "acme", PipelineCheckHoldsData); err != nil {
		t.Fatal(err)
	}
	stats, err := s.GetPipelineStats(DefaultProfileID)
	if err != nil {
		t.Fatal(err)
	}
	if stats[PipelineCheckHoldsData] != 1 {
		t.Fatalf("before approval the broker should be under Ready for removal, got %v", stats)
	}

	// Approval: the removal request is its own row, and it becomes the latest.
	if err := s.Add(&Record{BrokerID: "acme", BrokerName: "Acme", Status: StatusSent, SentAt: time.Now().Add(-time.Hour), Stage: StageRemove}); err != nil {
		t.Fatal(err)
	}
	stats, _ = s.GetPipelineStats(DefaultProfileID)
	if stats[PipelineCheckHoldsData] != 0 || stats[PipelineEmailSent] != 1 {
		t.Fatalf("after approval the broker should count once, under Email sent: %v", stats)
	}
	if all, _ := s.GetAllRequests(DefaultProfileID); len(all) != 2 {
		t.Fatalf("the check row must stay in the history, got %d rows", len(all))
	}
}

func TestCheckNoReplyIsDerivedFromAge(t *testing.T) {
	s := newTestStore(t)
	old := time.Now().Add(-40 * 24 * time.Hour)
	for _, r := range []*Record{
		{BrokerID: "silent", BrokerName: "Silent", Status: StatusSent, SentAt: old, Stage: StageCheck},
		{BrokerID: "recent", BrokerName: "Recent", Status: StatusSent, SentAt: time.Now().Add(-5 * 24 * time.Hour), Stage: StageCheck},
		{BrokerID: "failed", BrokerName: "Failed", Status: StatusFailed, SentAt: old, Stage: StageCheck},
		{BrokerID: "removal", BrokerName: "Removal", Status: StatusSent, SentAt: old},
	} {
		if err := s.Add(r); err != nil {
			t.Fatal(err)
		}
	}
	statusOf := func(id string) PipelineStatus {
		t.Helper()
		latest, err := s.LatestRequests(DefaultProfileID)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range latest {
			if r.BrokerID == id {
				return r.PipelineStatus
			}
		}
		t.Fatalf("broker %s not found", id)
		return ""
	}
	if got := statusOf("silent"); got != PipelineCheckNoReply {
		t.Errorf("a 40-day-old unanswered check should show as no reply, got %s", got)
	}
	if got := statusOf("recent"); got != PipelineCheckSent {
		t.Errorf("a 5-day-old check is still just sent, got %s", got)
	}
	if got := statusOf("failed"); got != PipelineCheckSent {
		t.Errorf("a check that never went out is not 'no reply', got %s", got)
	}
	if got := statusOf("removal"); got != PipelineEmailSent {
		t.Errorf("an old removal request is never 'no reply', got %s", got)
	}
	// It is derived, not stored.
	all, _ := s.GetAllRequests(DefaultProfileID)
	for _, r := range all {
		if r.PipelineStatus == PipelineCheckNoReply {
			t.Fatalf("check_no_reply must never be stored: %+v", r)
		}
	}

	// The window comes from the config, and a later reply clears the state.
	s.SetCheckSilenceDays(60)
	if got := statusOf("silent"); got != PipelineCheckSent {
		t.Errorf("inside a 60-day window the check is still just sent, got %s", got)
	}
	s.SetCheckSilenceDays(0)
	if got := statusOf("silent"); got != PipelineCheckNoReply {
		t.Errorf("zero restores the %d-day default, got %s", DefaultCheckSilenceDays, got)
	}
	if err := s.UpdatePipelineStatus(DefaultProfileID, "silent", PipelineCheckHoldsData); err != nil {
		t.Fatal(err)
	}
	if got := statusOf("silent"); got != PipelineCheckHoldsData {
		t.Errorf("a reply must clear no reply, got %s", got)
	}
}

func TestCheckStatusesOnlyMoveForward(t *testing.T) {
	s := newTestStore(t)
	if err := s.Add(&Record{BrokerID: "acme", BrokerName: "Acme", Status: StatusSent, SentAt: time.Now(), Stage: StageCheck}); err != nil {
		t.Fatal(err)
	}
	current := func() PipelineStatus {
		latest, _ := s.LatestRequests(DefaultProfileID)
		return latest[0].PipelineStatus
	}
	for _, step := range []struct {
		set    PipelineStatus
		expect PipelineStatus
	}{
		{PipelineCheckNeedsYou, PipelineCheckNeedsYou},   // sent -> needs you
		{PipelineCheckHoldsData, PipelineCheckHoldsData}, // needs you -> ready for removal
		{PipelineCheckSent, PipelineCheckHoldsData},      // a late acknowledgement can't undo it
		{PipelineCheckNeedsYou, PipelineCheckHoldsData},  // nor can a later "send ID"
	} {
		if err := s.UpdatePipelineStatus(DefaultProfileID, "acme", step.set); err != nil {
			t.Fatal(err)
		}
		if got := current(); got != step.expect {
			t.Fatalf("after setting %s the status is %s, want %s", step.set, got, step.expect)
		}
	}
	// A person's own decision always applies.
	if err := s.OverridePipelineStatus(DefaultProfileID, "acme", PipelineCheckNeedsYou); err != nil {
		t.Fatal(err)
	}
	if got := current(); got != PipelineCheckNeedsYou {
		t.Fatalf("override did not apply: %s", got)
	}
}

func TestPipelineStatusIsCheck(t *testing.T) {
	for _, s := range []PipelineStatus{PipelineCheckSent, PipelineCheckNeedsYou, PipelineCheckHoldsData, PipelineCheckNotFound, PipelineCheckNoReply} {
		if !s.IsCheck() {
			t.Errorf("%s should belong to the check step", s)
		}
	}
	for _, s := range []PipelineStatus{PipelineEmailSent, PipelineConfirmed, PipelineNoData, PipelineRejected, ""} {
		if s.IsCheck() {
			t.Errorf("%q should not belong to the check step", s)
		}
	}
}
