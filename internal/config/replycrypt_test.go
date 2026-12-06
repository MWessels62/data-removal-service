package config

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
)

const quoted = "We received your request about Realname Secretsurname, 42 Hidden Road, born 1985-05-05."

func rawBody(t *testing.T, dbPath string, id int64) string {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var body string
	if err := db.QueryRow(`SELECT COALESCE(email_body, '') FROM broker_responses WHERE id = ?`, id).Scan(&body); err != nil {
		t.Fatal(err)
	}
	return body
}

func TestRepliesToAnEncryptedProfileAreStoredEncrypted(t *testing.T) {
	saved := history.Replies
	history.Replies = ReplyCipher{}
	t.Cleanup(func() { history.Replies = saved })
	path := sealedConfig(t)
	if _, err := Load(path); err != nil { // registers the reply public key, as every command does
		t.Fatal(err)
	}
	dbPath := filepath.Join(t.TempDir(), "history.db")
	store, err := history.NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()

	// While locked: an inbox scan can still store the reply, encrypted.
	real := &history.BrokerResponse{ProfileID: "real", BrokerID: "acme", ResponseType: "no_data_held", EmailSubject: "Re: request", EmailBody: quoted, ReceivedAt: time.Now()}
	plain := &history.BrokerResponse{ProfileID: "test", BrokerID: "acme", ResponseType: "pending", EmailSubject: "Re: test", EmailBody: "hello test", ReceivedAt: time.Now()}
	for _, r := range []*history.BrokerResponse{real, plain} {
		if err := store.AddBrokerResponse(r); err != nil {
			t.Fatal(err)
		}
	}
	stored := rawBody(t, dbPath, real.ID)
	if !strings.HasPrefix(stored, history.SealedReplyPrefix) {
		t.Fatalf("stored body isn't encrypted: %q", stored)
	}
	assertNoRealValues(t, "the stored reply", stored)
	if rawBody(t, dbPath, plain.ID) != "hello test" {
		t.Error("a plain profile's reply was changed")
	}

	got, _ := store.GetBrokerResponseByID(real.ID, "real")
	if got.EmailBody != "" || !got.Sealed {
		t.Errorf("locked read = %q sealed %v", got.EmailBody, got.Sealed)
	}

	// Logged in: it reads as plain text everywhere.
	cfg, _ := Load(path)
	if err := cfg.UnlockProfile("real", pass); err != nil {
		t.Fatal(err)
	}
	got, _ = store.GetBrokerResponseByID(real.ID, "real")
	if got.EmailBody != quoted || got.Sealed {
		t.Errorf("unlocked read = %q sealed %v", got.EmailBody, got.Sealed)
	}

	// A sealed body moved to another profile doesn't open there.
	if _, ok := (ReplyCipher{}).OpenReply("test", stored); ok {
		t.Error("a reply opened under another profile")
	}

}

func TestSealAndUnsealExistingReplies(t *testing.T) {
	saved := history.Replies
	history.Replies = ReplyCipher{}
	resetKeys()
	t.Cleanup(func() { history.Replies = saved; resetKeys() })
	path := writeTestConfig(t, twoProfiles)
	dbPath := filepath.Join(t.TempDir(), "history.db")
	store, err := history.NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	old := &history.BrokerResponse{ProfileID: "real", BrokerID: "acme", ResponseType: "pending", EmailSubject: "s", EmailBody: quoted, ReceivedAt: time.Now()}
	if err := store.AddBrokerResponse(old); err != nil { // before sealing: plain
		t.Fatal(err)
	}
	cfg, _ := Load(path)
	if err := cfg.SealProfile("real", pass); err != nil {
		t.Fatal(err)
	}
	if n, err := store.SealRepliesFor("real"); err != nil || n != 1 {
		t.Fatalf("SealRepliesFor = %d, %v", n, err)
	}
	if body := rawBody(t, dbPath, old.ID); !strings.HasPrefix(body, history.SealedReplyPrefix) {
		t.Fatalf("not encrypted: %q", body)
	}
	if n, err := store.UnsealRepliesFor("real"); err != nil || n != 1 {
		t.Fatalf("UnsealRepliesFor = %d, %v", n, err)
	}
	if body := rawBody(t, dbPath, old.ID); body != quoted {
		t.Errorf("after unseal: %q", body)
	}
}
