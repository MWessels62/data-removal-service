package inbox

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
)

func TestReviewedStatus(t *testing.T) {
	for _, c := range []struct {
		stage history.Stage
		typ   string
		want  history.PipelineStatus
		ok    bool
	}{
		{history.StageRemove, "no_data_held", history.PipelineNoData, true},
		{history.StageRemove, "success", history.PipelineConfirmed, true},
		{history.StageRemove, "rejected", history.PipelineRejected, true},
		{history.StageRemove, "form_required", history.PipelineFormRequired, true},
		{history.StageRemove, "pending", "", false},
		{history.StageRemove, "unknown", "", false},
		{history.StageRemove, "holds_data", "", false},
		{history.StageCheck, "holds_data", history.PipelineCheckHoldsData, true},
		{history.StageCheck, "identity_required", history.PipelineCheckNeedsYou, true},
		{history.StageCheck, "no_data_held", history.PipelineNoData, true},
		{history.StageCheck, "bounced", "", false},
	} {
		got, ok := ReviewedStatus(c.stage, c.typ)
		if got != c.want || ok != c.ok {
			t.Errorf("ReviewedStatus(%s, %s) = %q, %v; want %q, %v", c.stage, c.typ, got, ok, c.want, c.ok)
		}
	}
}

// Intelius's case: a removal request, a "no data" reply that went to review,
// then a newer request. Accepting moves the latest request to No data held.
func TestAcceptReviewMovesTheLatestRequest(t *testing.T) {
	store, err := history.NewStore(filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	now := time.Now()
	add := func(sent time.Time) {
		if err := store.Add(&history.Record{ProfileID: "default", BrokerID: "intelius", BrokerName: "Intelius", Email: "privacy@intelius.com",
			Template: "gdpr", Status: history.StatusSent, SentAt: sent}); err != nil {
			t.Fatal(err)
		}
	}
	add(now.AddDate(0, 0, -11))
	reply := &history.BrokerResponse{ProfileID: "default", BrokerID: "intelius", BrokerName: "Intelius", ResponseType: "no_data_held",
		EmailSubject: "Your deletion request has been processed", Confidence: 0.5, NeedsReview: true, ReceivedAt: now.AddDate(0, 0, -6)}
	if err := store.AddBrokerResponse(reply); err != nil {
		t.Fatal(err)
	}
	add(now.AddDate(0, 0, -1))

	plan, err := PlanReview(store, "default", reply.ID)
	if err != nil || !plan.OK || plan.Status != history.PipelineNoData || plan.Stage != history.StageRemove {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	if _, err := AcceptReview(store, "default", reply.ID); err != nil {
		t.Fatal(err)
	}
	latest, _ := store.LatestRequests("default")
	if len(latest) != 1 || latest[0].PipelineStatus != history.PipelineNoData || latest[0].PipelineActor != "human" {
		t.Errorf("latest = %+v", latest)
	}
	if got, _ := store.GetBrokerResponseByID(reply.ID, "default"); got.NeedsReview {
		t.Error("the reply is still under review")
	}
	if _, err := AcceptReview(store, "other-profile", reply.ID); err == nil {
		t.Error("another profile's reply was accepted")
	}
}

func TestAcceptReviewOnACheckAndDismiss(t *testing.T) {
	store, err := history.NewStore(filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	now := time.Now()
	for _, id := range []string{"za", "ack"} {
		if err := store.Add(&history.Record{ProfileID: "default", BrokerID: id, BrokerName: id, Email: "io@" + id + ".example",
			Template: "access-popia", Status: history.StatusSent, SentAt: now.AddDate(0, 0, -5), Stage: history.StageCheck}); err != nil {
			t.Fatal(err)
		}
	}
	holds := &history.BrokerResponse{ProfileID: "default", BrokerID: "za", ResponseType: "holds_data", NeedsReview: true, ReceivedAt: now.AddDate(0, 0, -1)}
	ack := &history.BrokerResponse{ProfileID: "default", BrokerID: "ack", ResponseType: "pending", NeedsReview: true, ReceivedAt: now.AddDate(0, 0, -1), EmailSubject: "ack"}
	for _, r := range []*history.BrokerResponse{holds, ack} {
		if err := store.AddBrokerResponse(r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := AcceptReview(store, "default", holds.ID); err != nil {
		t.Fatal(err)
	}
	plan, err := AcceptReview(store, "default", ack.ID)
	if err != nil || plan.OK {
		t.Fatalf("accepting an acknowledgement: %+v %v", plan, err)
	}
	got := map[string]history.PipelineStatus{}
	latest, _ := store.LatestRequests("default")
	for _, r := range latest {
		got[r.BrokerID] = r.PipelineStatus
	}
	if got["za"] != history.PipelineCheckHoldsData || got["ack"] != history.PipelineCheckSent {
		t.Errorf("statuses = %v", got)
	}

	// Dismiss clears the flag and nothing else.
	other := &history.BrokerResponse{ProfileID: "default", BrokerID: "ack", ResponseType: "no_data_held", NeedsReview: true, ReceivedAt: now, EmailSubject: "second"}
	if err := store.AddBrokerResponse(other); err != nil {
		t.Fatal(err)
	}
	if err := DismissReview(store, "default", other.ID); err != nil {
		t.Fatal(err)
	}
	latest, _ = store.LatestRequests("default")
	for _, r := range latest {
		if r.BrokerID == "ack" && r.PipelineStatus != history.PipelineCheckSent {
			t.Errorf("dismiss changed ack to %s", r.PipelineStatus)
		}
	}
}
