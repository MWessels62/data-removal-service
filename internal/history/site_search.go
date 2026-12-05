package history

import (
	"fmt"
	"strings"
	"time"
)

// SentMethodSearch marks a check row that records a site search you did
// yourself (`delistd mark-checked`, or Record search result on the web). No
// mail went out, so it never counts toward the daily send cap, and the
// evidence export doesn't present it as a letter.
const SentMethodSearch = "search"

// SiteSearchTemplate is the template name stored on a search row, so lists
// that print a request's template say what it was.
const SiteSearchTemplate = "site-search"

// SearchResult is what a site search showed.
type SearchResult string

const (
	SearchFound    SearchResult = "found"     // a listing about you: Ready for removal
	SearchNotFound SearchResult = "not_found" // no listing: Not found (not the same as "no data held")
	SearchBlocked  SearchResult = "blocked"   // a bot check, CAPTCHA, login or paywall stopped the search: Needs you
)

// ParseSearchResult reads a result name. It accepts the stored names and the
// spellings a person is likely to type.
func ParseSearchResult(s string) (SearchResult, error) {
	switch strings.NewReplacer("-", "_", " ", "_").Replace(strings.ToLower(strings.TrimSpace(s))) {
	case "found":
		return SearchFound, nil
	case "not_found", "notfound", "none":
		return SearchNotFound, nil
	case "blocked":
		return SearchBlocked, nil
	}
	return "", fmt.Errorf("invalid search result %q: must be found, not-found or blocked", s)
}

// PipelineStatus is the check status the result puts the broker in.
func (r SearchResult) PipelineStatus() PipelineStatus {
	switch r {
	case SearchFound:
		return PipelineCheckHoldsData
	case SearchNotFound:
		return PipelineCheckNotFound
	}
	// Blocked: a bot wall is never "not found". You decide what to do.
	return PipelineCheckNeedsYou
}

// Label is the result in words, for CLI output and the web page.
func (r SearchResult) Label() string {
	switch r {
	case SearchFound:
		return "Found"
	case SearchNotFound:
		return "Not found"
	}
	return "Blocked"
}

// SearchResultFor reads a search row's result back from its status. ok is
// false for any row that isn't a recorded site search.
func SearchResultFor(r Record) (SearchResult, bool) {
	if r.SentMethod != SentMethodSearch {
		return "", false
	}
	switch r.PipelineStatus {
	case PipelineCheckHoldsData:
		return SearchFound, true
	case PipelineCheckNotFound:
		return SearchNotFound, true
	case PipelineCheckNeedsYou:
		return SearchBlocked, true
	}
	return "", false
}

// SearchRecord is the check row for a site search you did yourself. It is a
// row of its own, like a re-sent check, so an earlier result stays in the
// history. listingURL is kept only for a found result.
func SearchRecord(profileID, brokerID, brokerName, brokerEmail string, result SearchResult, listingURL string, at time.Time) *Record {
	if result != SearchFound {
		listingURL = ""
	}
	return &Record{
		ProfileID:      profileID,
		BrokerID:       brokerID,
		BrokerName:     brokerName,
		Email:          brokerEmail,
		Template:       SiteSearchTemplate,
		Status:         StatusSent,
		SentAt:         at,
		SentMethod:     SentMethodSearch,
		Stage:          StageCheck,
		PipelineStatus: result.PipelineStatus(),
		ListingURL:     listingURL,
	}
}
