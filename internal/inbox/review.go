package inbox

import (
	"fmt"

	"github.com/drumandbytes/delistd/internal/history"
)

// ReviewedStatus is the status accepting a reviewed reply of this type moves
// the request it answered to, in that step. ok is false for a reply that
// settles nothing (an acknowledgement, an unknown or a bounce): reviewing it
// only clears the flag.
func ReviewedStatus(stage history.Stage, responseType string) (history.PipelineStatus, bool) {
	t := ResponseType(responseType)
	switch t {
	case ResponsePending, ResponseUnknown, ResponseBounced, "":
		return "", false
	case ResponseNoData:
		return history.PipelineNoData, true
	}
	if stage == history.StageCheck {
		return checkStatusFor(ClassifiedResponse{Type: t})
	}
	switch t {
	case ResponseHoldsData, ResponseIdentityRequired:
		// Check-only classes; on a removal request they settle nothing.
		return "", false
	}
	return pipelineStatusFor(t), true
}

// ReviewPlan is what accepting a reviewed reply would do: move the broker's
// latest request in the step the reply answered to Status.
type ReviewPlan struct {
	Reply  *history.BrokerResponse
	Stage  history.Stage
	Status history.PipelineStatus
	OK     bool // false: accepting only clears the review flag
}

// PlanReview works out what accepting reply id would do, without changing
// anything, so a page or prompt can say so first.
func PlanReview(store *history.Store, profileID string, id int64) (ReviewPlan, error) {
	reply, err := store.GetBrokerResponseByID(id, profileID)
	if err != nil || reply == nil {
		return ReviewPlan{}, fmt.Errorf("no reply %d for this profile", id)
	}
	stage, err := store.StageForReply(profileID, reply.BrokerID, reply.ReceivedAt)
	if err != nil {
		return ReviewPlan{}, err
	}
	status, ok := ReviewedStatus(stage, reply.ResponseType)
	return ReviewPlan{Reply: reply, Stage: stage, Status: status, OK: ok}, nil
}

// AcceptReview is a person agreeing with a reply's classification: the
// broker's latest request in the step the reply answered moves to the status
// that classification means (recorded as the person's decision), then the
// reply leaves Needs Review. It returns the plan it carried out.
func AcceptReview(store *history.Store, profileID string, id int64) (ReviewPlan, error) {
	plan, err := PlanReview(store, profileID, id)
	if err != nil {
		return plan, err
	}
	if plan.OK {
		if err := store.OverridePipelineStatusForStage(profileID, plan.Reply.BrokerID, plan.Stage, plan.Status); err != nil {
			return plan, err
		}
	}
	return plan, store.MarkBrokerResponseReviewed(id, profileID)
}

// DismissReview clears the review flag and leaves the broker's status as it
// is: the person read the reply and it changes nothing.
func DismissReview(store *history.Store, profileID string, id int64) error {
	return store.MarkBrokerResponseReviewed(id, profileID)
}
