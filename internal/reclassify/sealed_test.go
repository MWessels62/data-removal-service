package reclassify

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
)

// lockedSealer stands in for an encrypted profile that is locked: bodies are
// stored "encrypted" and can't be opened.
type lockedSealer struct{}

func (lockedSealer) SealReply(profileID, plain string) (string, bool) {
	if profileID != "real" {
		return "", false
	}
	return history.SealedReplyPrefix + strings.Repeat("x", len(plain)), true
}
func (lockedSealer) OpenReply(string, string) (string, bool) { return "", false }

func TestReclassifyLeavesLockedRepliesAlone(t *testing.T) {
	saved := history.Replies
	history.Replies = lockedSealer{}
	t.Cleanup(func() { history.Replies = saved })
	store, err := history.NewStore(filepath.Join(t.TempDir(), "h.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	r := &history.BrokerResponse{ProfileID: "real", BrokerID: "acme", ResponseType: "no_data_held", Confidence: 0.85,
		EmailSubject: "Your request", EmailBody: "We hold no data about you.", ReceivedAt: time.Now()}
	if err := store.AddBrokerResponse(r); err != nil {
		t.Fatal(err)
	}
	sum, err := Run(context.Background(), store, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := store.GetBrokerResponseByID(r.ID, "real")
	if got.ResponseType != "no_data_held" || got.Confidence != 0.85 || sum.Updated != 0 {
		t.Errorf("a locked reply was reclassified: %q %v (updated %d)", got.ResponseType, got.Confidence, sum.Updated)
	}
}
