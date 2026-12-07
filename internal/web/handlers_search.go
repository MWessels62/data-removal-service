package web

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/config"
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
	Rows     []siteSearchRow
	Searched int  // sites with a recorded result
	OOB      bool // the count rides along with one card's htmx update
}

func newSiteSearchView(rows []siteSearchRow) siteSearchView {
	v := siteSearchView{Rows: rows}
	for _, row := range rows {
		if row.Result != "" {
			v.Searched++
		}
	}
	return v
}

// siteSearchError shows a message in the site's own card: in place for an
// htmx form, else by sending the browser back to the card.
func (s *Server) siteSearchError(w http.ResponseWriter, r *http.Request, id, msg string) {
	if isHTMX(r) {
		s.renderSiteSearchRow(w, r, id, url.Values{"site": {id}, "error": {msg}})
		return
	}
	http.Redirect(w, r, "/pipeline/search?site="+url.QueryEscape(id)+"&error="+url.QueryEscape(msg)+"#site-"+url.PathEscape(id), http.StatusSeeOther)
}

// renderSiteSearchRow answers an htmx form with just that site's card.
func (s *Server) renderSiteSearchRow(w http.ResponseWriter, r *http.Request, id string, q url.Values) {
	cfg := s.getConfig()
	if cfg == nil {
		http.Error(w, "No configuration", http.StatusInternalServerError)
		return
	}
	rows := s.siteSearchRows(cfg, s.activeProfile(r), q)
	for _, row := range rows {
		if row.ID == id {
			s.renderPartial(w, "partials/search-row.html", row)
			v := newSiteSearchView(rows)
			v.OOB = true
			s.renderPartial(w, "partials/search-count.html", v)
			return
		}
	}
	http.Error(w, "Site not found", http.StatusNotFound)
}

func (s *Server) handleSiteSearchPage(w http.ResponseWriter, r *http.Request) {
	cfg := s.getConfig()
	if cfg == nil || !cfg.HasProfile() {
		http.Redirect(w, r, "/setup", http.StatusFound)
		return
	}
	v := newSiteSearchView(s.siteSearchRows(cfg, s.activeProfile(r), r.URL.Query()))
	s.renderWithCSRF(w, r, "search.html", map[string]interface{}{"Title": "Search sites", "Search": v})
}

// siteSearchRows builds every people-search site's card; q carries the
// outcome of the last form (site, error, saved) for that site's card.
func (s *Server) siteSearchRows(cfg *config.Config, active config.NamedProfile, q url.Values) []siteSearchRow {
	var rows []siteSearchRow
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
		rows = append(rows, row)
	}
	return rows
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
		s.siteSearchError(w, r, b.ID, b.Name+" isn't a people-search site, so it can't be checked by searching it.")
		return
	}
	if s.historyStore == nil {
		http.Error(w, "History database not available", http.StatusInternalServerError)
		return
	}
	limitFormBody(w, r)
	if err := r.ParseForm(); err != nil {
		s.siteSearchError(w, r, b.ID, "Could not read the form.")
		return
	}
	result, err := history.ParseSearchResult(r.PostForm.Get("result"))
	if err != nil {
		s.siteSearchError(w, r, b.ID, "Not recorded: choose what the search showed (found me, not found or blocked).")
		return
	}
	listing := ""
	if result == history.SearchFound {
		if listing, err = b.CheckListingURL(r.PostForm.Get("listing_url")); err != nil {
			s.siteSearchError(w, r, b.ID, "Not recorded: "+err.Error()+".")
			return
		}
	}
	if err := s.historyStore.Add(history.SearchRecord(s.activeProfile(r).ID, b.ID, b.Name, b.Email, result, listing, time.Now())); err != nil {
		s.siteSearchError(w, r, b.ID, "Failed to record: "+err.Error())
		return
	}
	if isHTMX(r) {
		toast(w, "Recorded: "+b.Name+", "+strings.ToLower(result.Label()))
		s.renderSiteSearchRow(w, r, b.ID, url.Values{"site": {b.ID}, "saved": {"1"}})
		return
	}
	http.Redirect(w, r, "/pipeline/search?site="+url.QueryEscape(b.ID)+"&saved=1#site-"+url.PathEscape(b.ID), http.StatusSeeOther)
}
