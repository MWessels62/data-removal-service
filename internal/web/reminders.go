package web

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/drumandbytes/delistd/internal/config"
)

// yearlyReminder is something to do once a year that no broker asks for.
type yearlyReminder struct {
	ID       string
	Country  string // ISO code of the profiles it applies to
	Title    string
	Body     string
	LinkURL  string
	LinkText string
	// Opens is when it can first be done; before then it is shown as
	// upcoming, not due.
	Opens time.Time
}

// yearlyReminders: the South African National Opt-Out Registry, run by the
// National Consumer Commission under the Consumer Protection Act. Launched
// for direct marketers in October 2026; consumers can register from May 2027.
// Registering once doesn't stop marketers who ignore it, so the reminder
// comes back a year after each time it is done, to check the registration
// still covers every number and address in use.
var yearlyReminders = []yearlyReminder{{
	ID:      "za-opt-out-registry",
	Country: "ZA",
	Title:   "Register on the National Opt-Out Registry",
	Body: "The National Consumer Commission's free National Opt-Out Registry blocks direct marketing calls, " +
		"SMSes and other electronic messages from registered marketers. Register every phone number and email " +
		"address you use, and once a year check that they are all still listed. It is separate from your POPIA " +
		"removal requests: those make brokers delete your data, this stops marketers contacting you.",
	LinkURL:  "https://thencc.org.za/",
	LinkText: "National Consumer Commission",
	Opens:    time.Date(2027, time.May, 1, 0, 0, 0, 0, time.UTC),
}}

// reminderView is one yearly reminder for a profile.
type reminderView struct {
	yearlyReminder
	Due      bool
	Upcoming bool // not open yet
	LastDone time.Time
	NextDue  time.Time
}

func (s *Server) remindersFor(p config.NamedProfile, now time.Time) []reminderView {
	var out []reminderView
	for _, y := range yearlyReminders {
		if y.Country != "" && p.Country != y.Country {
			continue
		}
		v := reminderView{yearlyReminder: y, NextDue: y.Opens}
		if s.historyStore != nil {
			if t, ok, err := s.historyStore.ReminderLastDone(p.ID, y.ID); err == nil && ok {
				v.LastDone = t
				if next := t.AddDate(1, 0, 0); next.After(v.NextDue) {
					v.NextDue = next
				}
			}
		}
		v.Upcoming = now.Before(y.Opens)
		v.Due = !now.Before(v.NextDue)
		out = append(out, v)
	}
	return out
}

func (s *Server) dueReminders(p config.NamedProfile, now time.Time) []reminderView {
	var due []reminderView
	for _, v := range s.remindersFor(p, now) {
		if v.Due {
			due = append(due, v)
		}
	}
	return due
}

// handleReminderDone records a yearly reminder as done today; it comes back
// in a year.
func (s *Server) handleReminderDone(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "reminderID")
	p := s.activeProfile(r)
	now := time.Now()
	for _, v := range s.remindersFor(p, now) {
		if v.ID != id {
			continue
		}
		if v.Upcoming || s.historyStore == nil {
			break
		}
		if err := s.historyStore.ReminderDone(p.ID, id, now); err != nil {
			http.Error(w, "Couldn't save that", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/tasks#yearly", http.StatusSeeOther)
		return
	}
	http.Error(w, "No such reminder", http.StatusNotFound)
}

// lowerFirst lowercases a title's first letter for use mid-sentence.
func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}
