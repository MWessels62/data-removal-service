package web

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
	"github.com/go-chi/chi/v5"
)

// timelineEvent is one dated line on a broker's timeline.
type timelineEvent struct {
	At            time.Time
	Title, Detail string
	URL, Link     string // an optional link and its text
	Kind          string // letter, reply, search, problem
	// Reply is the reply's text for a reply event, shown when it's expanded.
	Reply *replyView
}

// timelineReplyLimit keeps a long reply's inline preview short; the reply's
// own page shows all of it.
const timelineReplyLimit = 2000

// handleBrokerTimeline lists everything that happened with one broker for the
// active profile, oldest first: letters, reminders, site searches and
// replies, and where it stands now. Reached from a broker's name in the
// Pipeline.
func (s *Server) handleBrokerTimeline(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "brokerID")
	profile := s.activeProfile(r)
	if s.historyStore == nil {
		http.Error(w, "History database not available", http.StatusInternalServerError)
		return
	}
	all, err := s.historyStore.GetAllRequests(profile.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	replies, err := s.historyStore.GetBrokerResponsesForExport(profile.ID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	name := id
	if b := s.brokers().FindByID(id); b != nil {
		name = b.Name
	}

	var events []timelineEvent
	var latest *history.Record
	var prev *history.Record
	for i := range all {
		r := all[i]
		if !strings.EqualFold(r.BrokerID, id) {
			continue
		}
		if r.BrokerName != "" {
			name = r.BrokerName
		}
		events = append(events, requestEvent(r, prev))
		if r.Status != history.StatusFailed {
			prev, latest = &all[i], &all[i]
		}
	}
	for _, rep := range replies {
		if !strings.EqualFold(rep.BrokerID, id) {
			continue
		}
		label := pipelineLabel(rep.ResponseType)
		if rep.NeedsReview {
			label += " (needs your review)"
		}
		rv := newReplyView(&rep, timelineReplyLimit)
		events = append(events, timelineEvent{At: rep.ReceivedAt, Kind: "reply", Title: "Reply: " + label,
			Detail: rep.EmailSubject, URL: fmt.Sprintf("/pipeline/responses/%d", rep.ID), Link: "Open its page", Reply: &rv})
	}
	if len(events) == 0 {
		http.Error(w, "Nothing on record for this broker in this profile", http.StatusNotFound)
		return
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].At.Before(events[j].At) })

	now, nowKind, dueText, dueTone := "", "", "", ""
	if latest != nil {
		for _, l := range mustLatest(s, profile.ID) {
			if strings.EqualFold(l.BrokerID, id) {
				nowKind = string(l.PipelineStatus)
				now = pipelineLabel(nowKind)
			}
		}
		if _, report, err := s.reportFor(profile); err == nil && waitingStatus(nowKind) {
			if due, ok := replyDeadlines(report)[latest.BrokerID]; ok {
				dueText, dueTone = dueChip(due, time.Now())
			}
		}
	}
	s.renderWithCSRF(w, r, "timeline.html", map[string]interface{}{
		"Title": name, "BrokerName": name, "BrokerID": id, "Now": now, "NowKind": nowKind, "Due": dueText, "DueTone": dueTone, "Events": events,
	})
}

func mustLatest(s *Server, profileID string) []history.Record {
	l, _ := s.historyStore.LatestRequests(profileID)
	return l
}

func requestEvent(r history.Record, prev *history.Record) timelineEvent {
	e := timelineEvent{At: r.SentAt, Kind: "letter"}
	how := ""
	if r.SentMethod == "manual" {
		how = ", sent by hand"
	}
	switch {
	case r.Status == history.StatusFailed:
		e.Kind, e.Title, e.Detail = "problem", "Letter failed to send", r.Error
		return e
	case r.SentMethod == history.SentMethodSearch:
		e.Kind = "search"
		res, _ := history.SearchResultFor(r)
		e.Title = "Searched its site: " + res.Label()
		if r.ListingURL != "" {
			e.URL, e.Link = r.ListingURL, "The listing"
		}
		return e
	case r.Stage == history.StageCheck:
		e.Title = "Check sent" + how
		if prev != nil && prev.Stage == history.StageCheck && prev.SentMethod != history.SentMethodSearch &&
			(prev.PipelineStatus == "" || prev.PipelineStatus == history.PipelineCheckSent) {
			e.Title = "Reminder sent" + how
		}
		e.Detail = "Asked whether it holds anything about you (name and email only), to " + r.Email
	default:
		e.Title = "Removal request sent" + how
		e.Detail = "To " + r.Email
		if r.MinimalProfile {
			e.Detail += ", with your name and email only"
		}
	}
	return e
}
