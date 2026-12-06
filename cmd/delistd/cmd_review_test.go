package main

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/smtptest"
)

func TestReviewListAcceptAndDismiss(t *testing.T) {
	e := newCheckEnv(t, checkConfig(smtptest.Start(t), ""))
	store := openStore(t, e)
	now := time.Now()
	for _, id := range []string{"eu-one", "us-one"} {
		if err := store.Add(&history.Record{ProfileID: "default", BrokerID: id, BrokerName: id, Email: "x@" + id + ".example",
			Template: "gdpr", Status: history.StatusSent, SentAt: now.AddDate(0, 0, -3)}); err != nil {
			t.Fatal(err)
		}
	}
	nodata := &history.BrokerResponse{ProfileID: "default", BrokerID: "eu-one", BrokerName: "EU One", ResponseType: "no_data_held",
		EmailSubject: "Your request", NeedsReview: true, ReceivedAt: now.AddDate(0, 0, -1)}
	ack := &history.BrokerResponse{ProfileID: "default", BrokerID: "us-one", BrokerName: "US One", ResponseType: "no_data_held",
		EmailSubject: "Maybe nothing", NeedsReview: true, ReceivedAt: now.AddDate(0, 0, -1)}
	for _, r := range []*history.BrokerResponse{nodata, ack} {
		if err := store.AddBrokerResponse(r); err != nil {
			t.Fatal(err)
		}
	}
	id := strconv.FormatInt(nodata.ID, 10)

	out, err := e.run(t, "", "review")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "2 repl(ies) need review", "["+id+"] EU One · no_data_held", `--accept moves its latest removal request to "no_data_held"`)

	out, err = e.run(t, "", "review", "--accept", id)
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, `EU One: its latest removal request is now "no_data_held", as your decision`)
	if _, err = e.run(t, "", "review", "--dismiss", strconv.FormatInt(ack.ID, 10)); err != nil {
		t.Fatal(err)
	}
	got := map[string]history.PipelineStatus{}
	latest, _ := store.LatestRequests("default")
	for _, r := range latest {
		got[r.BrokerID] = r.PipelineStatus
	}
	if got["eu-one"] != history.PipelineNoData || got["us-one"] != history.PipelineEmailSent {
		t.Errorf("statuses = %v", got)
	}
	out, _ = e.run(t, "", "review")
	mustContain(t, out, "No replies need review")
	if _, err := e.run(t, "", "review", "--accept", "999"); err == nil || !strings.Contains(err.Error(), "no reply 999") {
		t.Errorf("unknown id: %v", err)
	}
}
