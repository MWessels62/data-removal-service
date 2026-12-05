package history

import (
	"testing"
	"time"
)

func TestSendStatusIsKeptPerStep(t *testing.T) {
	s := newTestStore(t)
	earlier, later := time.Now().Add(-48*time.Hour), time.Now().Add(-time.Hour)
	for _, r := range []*Record{
		{BrokerID: "acme", BrokerName: "Acme", Status: StatusSent, SentAt: earlier, Stage: StageRemove},
		{BrokerID: "acme", BrokerName: "Acme", Status: StatusFailed, SentAt: later, Stage: StageCheck},
		{BrokerID: "only-check", BrokerName: "Only check", Status: StatusSent, SentAt: later, Stage: StageCheck},
	} {
		if err := s.Add(r); err != nil {
			t.Fatal(err)
		}
	}

	removal, err := s.GetBrokerStatusesForStage(DefaultProfileID, StageRemove)
	if err != nil {
		t.Fatal(err)
	}
	if st := removal["acme"]; st.Status != StatusSent || st.TotalSent != 1 || st.LastSent.Sub(earlier).Abs() > time.Second {
		t.Errorf("removal status of acme = %+v, want the one sent removal request", st)
	}
	if _, ok := removal["only-check"]; ok {
		t.Error("a broker that only had a check has no removal history")
	}

	checks, _ := s.GetBrokerStatusesForStage(DefaultProfileID, StageCheck)
	if st := checks["acme"]; st.Status != StatusFailed || st.TotalSent != 1 {
		t.Errorf("check status of acme = %+v, want the one failed check", st)
	}

	// The old call still sees the latest request across both steps.
	all, _ := s.GetAllBrokerStatuses(DefaultProfileID)
	if st := all["acme"]; st.Status != StatusFailed || st.TotalSent != 2 {
		t.Errorf("all-steps status of acme = %+v", st)
	}

	one, err := s.GetBrokerStatusForStage(DefaultProfileID, "acme", StageRemove)
	if err != nil || one.Status != StatusSent || one.TotalSent != 1 {
		t.Errorf("GetBrokerStatusForStage(remove) = %+v %v", one, err)
	}
	if one, _ := s.GetBrokerStatusForStage(DefaultProfileID, "only-check", StageRemove); one.TotalSent != 0 || one.Status != "" {
		t.Errorf("only-check has no removal status, got %+v", one)
	}

	lastRemoval, _ := s.LastSuccessfulSendTimesForStage(DefaultProfileID, StageRemove)
	lastCheck, _ := s.LastSuccessfulSendTimesForStage(DefaultProfileID, StageCheck)
	if lastRemoval["acme"].IsZero() || !lastRemoval["only-check"].IsZero() {
		t.Errorf("removal send times = %v", lastRemoval)
	}
	if !lastCheck["acme"].IsZero() || lastCheck["only-check"].IsZero() {
		t.Errorf("check send times = %v (acme's check failed, only-check's was sent)", lastCheck)
	}
}

func TestReadyForRemoval(t *testing.T) {
	s := newTestStore(t)
	add := func(id string, ago time.Duration, stage Stage, status PipelineStatus) {
		t.Helper()
		if err := s.Add(&Record{BrokerID: id, BrokerName: id, Status: StatusSent, SentAt: time.Now().Add(-ago), Stage: stage}); err != nil {
			t.Fatal(err)
		}
		if status != "" {
			if err := s.OverridePipelineStatus(DefaultProfileID, id, status); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("zeta", 3*time.Hour, StageCheck, PipelineCheckHoldsData)
	add("alpha", 3*time.Hour, StageCheck, PipelineCheckHoldsData)
	add("waiting", 3*time.Hour, StageCheck, "")
	add("nothing", 3*time.Hour, StageCheck, PipelineNoData)
	// approved already: its removal request is now the latest row
	add("approved", 3*time.Hour, StageCheck, PipelineCheckHoldsData)
	add("approved", time.Hour, StageRemove, "")

	ready, err := s.ReadyForRemoval(DefaultProfileID)
	if err != nil {
		t.Fatal(err)
	}
	if len(ready) != 2 || ready[0].BrokerID != "alpha" || ready[1].BrokerID != "zeta" {
		t.Fatalf("ReadyForRemoval = %+v, want alpha and zeta in order", ready)
	}
}
