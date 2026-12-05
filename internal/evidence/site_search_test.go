package evidence

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
)

// A site search you recorded yourself is shown as a search, not a letter: no
// recipient, legal basis or reconstructed email, no reply due, and it doesn't
// count as a request or make the broker "contacted".
func TestSiteSearchIsReportedAsASearchNotALetter(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	searched := now.AddDate(0, 0, -60)
	requests := []history.Record{
		*history.SearchRecord("default", "acme", "Acme Data", "privacy@acme.example", history.SearchFound, "https://acme.example/p/jane", searched),
	}
	rep := Build(testProfile(), requests, nil, testBrokerDB(), testEngine(t), time.Time{}, now)
	acme := findBroker(t, rep, "acme")
	if len(acme.Requests) != 1 {
		t.Fatalf("requests = %d", len(acme.Requests))
	}
	re := acme.Requests[0]
	if !re.SiteSearch || re.SearchResult != "found" || re.ListingURL != "https://acme.example/p/jane" {
		t.Errorf("search fields = %v %q %q", re.SiteSearch, re.SearchResult, re.ListingURL)
	}
	if re.Recipient != "" || re.LegalBasis != "" || re.RenderedBody != "" || re.Stage != "check" {
		t.Errorf("a search reads as a letter: %+v", re)
	}
	if acme.CheckDeadlineDate != nil || acme.CheckPastDeadline || acme.DeadlineDate != nil {
		t.Errorf("a search got a reply deadline: check %v past %v removal %v", acme.CheckDeadlineDate, acme.CheckPastDeadline, acme.DeadlineDate)
	}
	if acme.PipelineStatus != string(history.PipelineCheckHoldsData) {
		t.Errorf("pipeline status = %q", acme.PipelineStatus)
	}
	if s := rep.Summary; s.TotalRequests != 0 || s.Sent != 0 || s.BrokersContacted != 0 || len(s.CheckPastDeadline) != 0 {
		t.Errorf("summary counts a search as a request: %+v", s)
	}

	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"site_search":true`, `"search_result":"found"`, `"listing_url":"https://acme.example/p/jane"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("JSON is missing %s", want)
		}
	}
	html, err := RenderHTML(rep)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), "Searched the broker's public site") || !strings.Contains(string(html), "No request was sent") {
		t.Errorf("HTML doesn't describe the search:\n%s", html)
	}
}

// Rows that aren't searches keep their fields out of the JSON.
func TestSearchFieldsAreOmittedForLetters(t *testing.T) {
	now := time.Now()
	requests := []history.Record{{BrokerID: "acme", Template: "gdpr", Status: history.StatusSent, SentAt: now}}
	raw, err := json.Marshal(Build(testProfile(), requests, nil, testBrokerDB(), testEngine(t), time.Time{}, now))
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"site_search", "search_result", "listing_url"} {
		if strings.Contains(string(raw), field) {
			t.Errorf("a letter's JSON has %s", field)
		}
	}
}
