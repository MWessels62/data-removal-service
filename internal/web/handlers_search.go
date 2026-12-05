package web

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
	"github.com/go-chi/chi/v5"
)

// siteSearchRow is one people-search site on the Search sites page.
type siteSearchRow struct {
	ID, Name, SearchURL, OptOutURL string
	// Result is the last recorded search ("" when never searched), with its
	// date and, for a found result, the listing link.
	Result  history.SearchResult
	At      time.Time
	Listing string
	// Moved is true once a later request (a removal, or a check letter) has
	// taken the broker past this search in the Pipeline.
	Moved    bool
	FormOnly bool
	// Again is true when options.recheck_days says to search the site again.
	Again bool
	// Error and Saved are the outcome of the last form sent for this site,
	// shown in its own card because the page scrolls to it.
	Error string
	Saved bool
}

// siteSearchView is the web side of `delistd mark-checked`.
type siteSearchView struct {
	Rows []siteSearchRow
}

// siteSearchError sends the browser back to the site's card with a message.
func siteSearchError(w http.ResponseWriter, r *http.Request, id, msg string) {
	http.Redirect(w, r, "/pipeline/search?site="+url.QueryEscape(id)+"&error="+url.QueryEscape(msg)+"#site-"+url.PathEscape(id), http.StatusSeeOther)
}

func (s *Server) handleSiteSearchPage(w http.ResponseWriter, r *http.Request) {
	cfg := s.getConfig()
	if cfg == nil || !cfg.HasProfile() {
		http.Redirect(w, r, "/setup", http.StatusFound)
		return
	}
	active := s.activeProfile(r)
	q := r.URL.Query()
	v := siteSearchView{}

	lastSearch := map[string]history.Record{}
	lastAny := map[string]history.Record{}
	if s.historyStore != nil {
		all, _ := s.historyStore.GetAllRequests(active.ID)
		for _, rec := range all { // oldest first: the last one wins
			lastAny[rec.BrokerID] = rec
			if rec.SentMethod == history.SentMethodSearch {
				lastSearch[rec.BrokerID] = rec
			}
		}
	}
	due := s.dueChecks(cfg, active.ID)
	for _, b := range s.brokers().Brokers {
		if !b.SiteSearchable() {
			continue
		}
		row := siteSearchRow{ID: b.ID, Name: b.Name, SearchURL: b.SearchURL(), OptOutURL: b.OptOutURL, FormOnly: strings.TrimSpace(b.Email) == ""}
		if rec, ok := lastSearch[b.ID]; ok {
			if res, ok := history.SearchResultFor(rec); ok {
				row.Result, row.At, row.Listing = res, rec.SentAt, rec.ListingURL
				row.Moved = lastAny[b.ID].ID != rec.ID
			}
		}
		row.Again = due[b.ID].Kind == history.DueResearch
		if q.Get("site") == b.ID {
			row.Error, row.Saved = q.Get("error"), q.Get("error") == "" && q.Get("saved") == "1"
		}
		v.Rows = append(v.Rows, row)
	}
	s.renderWithCSRF(w, r, "search.html", map[string]interface{}{"Title": "Search sites", "Search": v})
}

// handleAPISiteSearchRecord records one site search result, the web side of
// `delistd mark-checked <id> --found <link> | --not-found | --blocked`.
func (s *Server) handleAPISiteSearchRecord(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "brokerID")
	b := s.brokers().FindByID(id)
	if b == nil {
		http.Error(w, "Broker not found", http.StatusNotFound)
		return
	}
	if !b.SiteSearchable() {
		siteSearchError(w, r, b.ID, b.Name+" isn't a people-search site, so it can't be checked by searching it.")
		return
	}
	if s.historyStore == nil {
		http.Error(w, "History database not available", http.StatusInternalServerError)
		return
	}
	limitFormBody(w, r)
	if err := r.ParseForm(); err != nil {
		siteSearchError(w, r, b.ID, "Could not read the form.")
		return
	}
	result, err := history.ParseSearchResult(r.PostForm.Get("result"))
	if err != nil {
		siteSearchError(w, r, b.ID, "Not recorded: choose what the search showed (found me, not found or blocked).")
		return
	}
	listing := ""
	if result == history.SearchFound {
		if listing, err = b.CheckListingURL(r.PostForm.Get("listing_url")); err != nil {
			siteSearchError(w, r, b.ID, "Not recorded: "+err.Error()+".")
			return
		}
	}
	if err := s.historyStore.Add(history.SearchRecord(s.activeProfile(r).ID, b.ID, b.Name, b.Email, result, listing, time.Now())); err != nil {
		siteSearchError(w, r, b.ID, "Failed to record: "+err.Error())
		return
	}
	http.Redirect(w, r, "/pipeline/search?site="+url.QueryEscape(b.ID)+"&saved=1#site-"+url.PathEscape(b.ID), http.StatusSeeOther)
}
