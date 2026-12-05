package reclassify

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
)

// A rescan re-reads each reply as an answer to the step it came after, so a
// check's "holds data" verdict survives it.
func TestRunKeepsCheckVerdicts(t *testing.T) {
	store, err := history.NewStore(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if err := store.Add(&history.Record{BrokerID: "bureau", BrokerName: "Bureau", Status: history.StatusSent, SentAt: time.Now().Add(-48 * time.Hour), Stage: history.StageCheck}); err != nil {
		t.Fatal(err)
	}
	seed(t, store, "", "bureau", "unknown", "Re: POPIA request", "We can confirm that we hold personal information about you.")

	if _, err := Run(context.Background(), store, nil, nil); err != nil {
		t.Fatal(err)
	}
	resps, _ := store.GetAllBrokerResponses()
	if len(resps) != 1 || resps[0].ResponseType != "holds_data" {
		t.Fatalf("after a rescan the reply is %+v, want holds_data", resps)
	}
}
