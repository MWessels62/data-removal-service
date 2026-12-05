package inbox

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
)

func checkReply(body string) *Email {
	return &Email{From: "io@bureau.example", BrokerID: "bureau", BrokerName: "Bureau", Subject: "Re: POPIA section 23(1)(a) request", Body: body}
}

func TestClassifyCheckReplyReadsTheBrokersOwnAnswer(t *testing.T) {
	for _, c := range []struct {
		name, body string
		want       ResponseType
		review     bool
	}{
		{"holds, confirm", "Dear Ms Testperson\n\nWe can confirm that we hold personal information about you, namely your name and email address.\n\nRegards", ResponseHoldsData, false},
		{"holds, records show", "Our records show the following information: name, email address and a marketing profile.", ResponseHoldsData, false},
		{"holds, found", "We have found records matching your details in our marketing database.", ResponseHoldsData, false},
		{"holds and wants ID", "We hold the following information about you: name and email. Please provide a certified copy of your ID so we can action any further request.", ResponseHoldsData, false},
		{"wants ID", "Before we can respond to your request we need to verify your identity. Please send a certified copy of your identity document.", ResponseIdentityRequired, false},
		{"nothing held", "We do not hold any personal information about you.", ResponseNoData, false},
		{"conditional", "We will check our systems. If we hold any information we will let you know. We may hold data under another name.", ResponseUnknown, true},
	} {
		r := ClassifyCheckReply(checkReply(c.body))
		if r.Type != c.want || (c.review != r.NeedsReview && c.want != ResponseUnknown) {
			t.Errorf("%s: got %s (review %v, %.2f), want %s", c.name, r.Type, r.NeedsReview, r.Confidence, c.want)
		}
		if c.want == ResponseUnknown {
			if _, moves := checkStatusFor(r); moves {
				t.Errorf("%s: an uncertain reply must not move the check (%s)", c.name, r.Type)
			}
		}
	}
}

// Our own letter asks exactly these questions; a reply that quotes it must not
// be read as the broker's answer.
func TestClassifyCheckReplyIgnoresOurQuotedLetter(t *testing.T) {
	body := "Thank you, we have received your request and are looking into it.\n\n" +
		"On 3 Dec 2026, Thandi Testperson wrote:\n" +
		"> Please confirm, free of charge, whether or not you hold personal information about me.\n" +
		"> We hold personal information about you would be a complete answer.\n" +
		"> Section 23(1) refers to adequate proof of identity. Please provide a copy of your ID only if needed.\n"
	r := ClassifyCheckReply(checkReply(body))
	if r.Type == ResponseHoldsData || r.Type == ResponseIdentityRequired {
		t.Fatalf("read our quoted letter as the answer: %s (%s)", r.Type, r.Reason)
	}
}

func TestClassifyForStageLeavesRemovalRepliesAlone(t *testing.T) {
	e := checkReply("We can confirm that we hold personal information about you.")
	if r := ClassifyForStage(e, history.StageRemove); r.Type == ResponseHoldsData {
		t.Error("a reply to a removal request is classified as before, without the check verdicts")
	}
	if r := ClassifyForStage(e, history.StageCheck); r.Type != ResponseHoldsData {
		t.Errorf("a reply to a check: %s", r.Type)
	}
}

func TestCheckStatusFor(t *testing.T) {
	for typ, want := range map[ResponseType]history.PipelineStatus{
		ResponseHoldsData:            history.PipelineCheckHoldsData,
		ResponseIdentityRequired:     history.PipelineCheckNeedsYou,
		ResponseFormRequired:         history.PipelineCheckNeedsYou,
		ResponseConfirmationRequired: history.PipelineCheckNeedsYou,
		ResponseRejected:             history.PipelineRejected,
	} {
		if got, ok := checkStatusFor(ClassifiedResponse{Type: typ}); !ok || got != want {
			t.Errorf("%s -> %s %v, want %s", typ, got, ok, want)
		}
	}
	for _, typ := range []ResponseType{ResponsePending, ResponseUnknown, ResponseSuccess, ResponseBounced} {
		if _, ok := checkStatusFor(ClassifiedResponse{Type: typ}); ok {
			t.Errorf("%s should not move a check", typ)
		}
	}
	if _, ok := checkStatusFor(ClassifiedResponse{Type: ResponseHoldsData, NeedsReview: true}); ok {
		t.Error("a reply flagged for review moves nothing")
	}
}

// End to end through RecordReply: replies to checks move the check row, and a
// late reply to a check doesn't touch the removal request sent after it.
func TestRecordReplyMovesTheCheck(t *testing.T) {
	store, err := history.NewStore(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	day := 24 * time.Hour
	now := time.Now()
	add := func(id string, ago time.Duration, stage history.Stage) {
		t.Helper()
		if err := store.Add(&history.Record{ProfileID: "jane", BrokerID: id, BrokerName: id, Email: "io@" + id + ".example", Status: history.StatusSent, SentAt: now.Add(-ago), Stage: stage}); err != nil {
			t.Fatal(err)
		}
	}
	reply := func(id, body string, ago time.Duration) {
		t.Helper()
		e := &Email{From: "io@" + id + ".example", BrokerID: id, BrokerName: id, Subject: "Re: your request", Body: body, ReceivedAt: now.Add(-ago)}
		if _, _, err := RecordReplyForProfile(store, e, "jane", false); err != nil {
			t.Fatal(err)
		}
	}
	add("holds", 5*day, history.StageCheck)
	add("wantsid", 5*day, history.StageCheck)
	add("nothing", 5*day, history.StageCheck)
	add("late", 10*day, history.StageCheck)
	add("late", 1*day, history.StageRemove) // the removal request went out before the check's reply was read
	add("removal", 5*day, history.StageRemove)

	reply("holds", "We can confirm that we hold personal information about you.", 2*day)
	reply("wantsid", "Please send a certified copy of your ID document.", 2*day)
	reply("nothing", "We do not hold any personal information about you.", 2*day)
	reply("late", "We have found records matching your details.", 5*day)
	reply("removal", "We can confirm that we hold personal information about you.", 2*day)

	status := map[string]history.PipelineStatus{}
	latest, _ := store.LatestRequests("jane")
	for _, r := range latest {
		status[r.BrokerID] = r.PipelineStatus
	}
	for id, want := range map[string]history.PipelineStatus{
		"holds":   history.PipelineCheckHoldsData,
		"wantsid": history.PipelineCheckNeedsYou,
		"nothing": history.PipelineNoData,
		"late":    history.PipelineEmailSent, // its latest row is the removal request, untouched
		"removal": history.PipelineAwaitingResponse,
	} {
		if status[id] != want {
			t.Errorf("%s is at %s, want %s", id, status[id], want)
		}
	}
	all, _ := store.GetAllRequests("jane")
	for _, r := range all {
		if r.BrokerID == "late" && r.Stage == history.StageCheck && r.PipelineStatus != history.PipelineCheckHoldsData {
			t.Errorf("the late reply should have moved the check row, which is at %s", r.PipelineStatus)
		}
	}
	ready, _ := store.ReadyForRemoval("jane")
	if len(ready) != 1 || ready[0].BrokerID != "holds" {
		t.Errorf("ReadyForRemoval = %+v, want just holds", ready)
	}
}
