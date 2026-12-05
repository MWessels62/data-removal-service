package history

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestSearchResultsMoveTheCheckToTheirStatus(t *testing.T) {
	store := newTestStore(t)
	now := time.Now()
	for id, res := range map[string]SearchResult{"site-found": SearchFound, "site-none": SearchNotFound, "site-blocked": SearchBlocked} {
		if err := store.Add(SearchRecord("default", id, id, "", res, "https://"+id+".example/me", now)); err != nil {
			t.Fatal(err)
		}
	}
	latest, err := store.LatestRequests("default")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Record{}
	for _, r := range latest {
		got[r.BrokerID] = r
	}
	for id, want := range map[string]PipelineStatus{"site-found": PipelineCheckHoldsData, "site-none": PipelineCheckNotFound, "site-blocked": PipelineCheckNeedsYou} {
		r := got[id]
		if r.PipelineStatus != want || r.Stage != StageCheck || r.SentMethod != SentMethodSearch {
			t.Errorf("%s: status %q stage %q method %q, want %q check search", id, r.PipelineStatus, r.Stage, r.SentMethod, want)
		}
	}
	// Only a found result keeps its link.
	if got["site-found"].ListingURL != "https://site-found.example/me" || got["site-none"].ListingURL != "" || got["site-blocked"].ListingURL != "" {
		t.Errorf("listing links: found %q, none %q, blocked %q", got["site-found"].ListingURL, got["site-none"].ListingURL, got["site-blocked"].ListingURL)
	}
	// A blocked search is never read as "no listing" or as silence.
	if got["site-blocked"].PipelineStatus == PipelineCheckNoReply {
		t.Error("a blocked search shows as No reply")
	}

	ready, err := store.ReadyForRemoval("default")
	if err != nil || len(ready) != 1 || ready[0].BrokerID != "site-found" {
		t.Fatalf("ReadyForRemoval = %v, %v; want only site-found", ready, err)
	}
	actions, err := store.GetActionItems("default")
	if err != nil {
		t.Fatal(err)
	}
	var waiting []string
	for _, r := range actions.Checks {
		waiting = append(waiting, r.BrokerID)
	}
	if len(waiting) != 2 {
		t.Errorf("Action Required checks = %v, want site-found and site-blocked", waiting)
	}
}

func TestSearchRowsDontUseTheDailySendCap(t *testing.T) {
	store := newTestStore(t)
	now := time.Now()
	if err := store.Add(SearchRecord("default", "site", "Site", "", SearchNotFound, "", now)); err != nil {
		t.Fatal(err)
	}
	if err := store.Add(&Record{ProfileID: "default", BrokerID: "mail", BrokerName: "Mail", Email: "a@b.example", Template: "gdpr", Status: StatusSent, SentAt: now}); err != nil {
		t.Fatal(err)
	}
	n, err := store.CountSentSince("default", now.Add(-time.Hour))
	if err != nil || n != 1 {
		t.Errorf("CountSentSince = %d, %v; want 1 (the email only)", n, err)
	}
}

func TestSearchResultForIgnoresOtherRows(t *testing.T) {
	if _, ok := SearchResultFor(Record{SentMethod: "manual", Stage: StageCheck, PipelineStatus: PipelineCheckHoldsData}); ok {
		t.Error("a check letter sent by hand was read as a site search")
	}
	if res, ok := SearchResultFor(Record{SentMethod: SentMethodSearch, PipelineStatus: PipelineCheckNotFound}); !ok || res != SearchNotFound {
		t.Errorf("SearchResultFor = %q, %v", res, ok)
	}
}

func TestParseSearchResult(t *testing.T) {
	for in, want := range map[string]SearchResult{"found": SearchFound, "Not-Found": SearchNotFound, "not found": SearchNotFound, "not_found": SearchNotFound, " blocked ": SearchBlocked} {
		if got, err := ParseSearchResult(in); err != nil || got != want {
			t.Errorf("ParseSearchResult(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "maybe", "no_data_held"} {
		if _, err := ParseSearchResult(in); err == nil {
			t.Errorf("ParseSearchResult(%q) accepted", in)
		}
	}
}

func TestMigrationAddsListingURLToAnOlderDatabase(t *testing.T) {
	// A database from the first check-step build has a stage column but no
	// listing_url. Opening it adds the column; its rows read back with none.
	dbPath := filepath.Join(t.TempDir(), "older.db")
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
			sent_method TEXT DEFAULT 'smtp',
			stage TEXT NOT NULL DEFAULT 'remove'
		)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO removal_requests (broker_id, broker_name, email, template, status, sent_at, stage, pipeline_status)
		VALUES ('old', 'Old', 'old@example.com', 'access-popia', 'sent', ?, 'check', 'check_sent')`, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	store, err := NewStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if err := store.Add(SearchRecord("default", "old", "Old", "old@example.com", SearchFound, "https://old.example/me", time.Now())); err != nil {
		t.Fatal(err)
	}
	all, err := store.GetAllRequests("default")
	if err != nil || len(all) != 2 {
		t.Fatalf("GetAllRequests = %d rows, %v", len(all), err)
	}
	if all[0].ListingURL != "" || all[1].ListingURL != "https://old.example/me" {
		t.Errorf("listing links = %q, %q", all[0].ListingURL, all[1].ListingURL)
	}
}
