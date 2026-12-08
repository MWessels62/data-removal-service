package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/evidence"
	"github.com/drumandbytes/delistd/internal/history"
)

// statusTone is the one colour mapping for statuses and reply types, used on
// every page: success (done), warning (needs you), error (a problem) or
// neutral (waiting).
func statusTone(kind string) string {
	switch kind {
	case "confirmed", "success", "no_data_held", "check_not_found", "not_found":
		return "success"
	case "form_required", "form", "manual_form", "check_needs_you", "check_holds_data", "identity_required",
		"holds_data", "awaiting_confirmation", "confirmation_required", "confirm", "confirmation", "captcha",
		"awaiting_captcha", "review", "due_reminder", "due_recheck", "due_research", "found":
		return "warning"
	case "rejected", "failed", "bounced", "check_no_reply", "complaint", "blocked":
		return "error"
	}
	return "neutral"
}

// moleFor names the mole drawing for a Pipeline row (mole designs): its own
// prop for the four things you do by hand, otherwise the status colour's.
func moleFor(kind string) string {
	switch kind {
	case "captcha", "awaiting_captcha":
		return "captcha"
	case "form", "manual_form", "form_required":
		return "form"
	case "confirm", "confirmation", "confirmation_required", "awaiting_confirmation":
		return "confirm"
	case "review":
		return "review"
	}
	return statusTone(kind)
}

// when renders t as "3 days ago" / "in 5 days", with the full date on hover.
func when(t time.Time) template.HTML {
	if t.IsZero() {
		return ""
	}
	return template.HTML(fmt.Sprintf(`<time datetime="%s" title="%s">%s</time>`,
		t.Format(time.RFC3339), template.HTMLEscapeString(t.Format("2 Jan 2006, 15:04")), template.HTMLEscapeString(relative(t, time.Now()))))
}

func relative(t, now time.Time) string {
	d := now.Sub(t)
	future := d < 0
	if future {
		d = -d
	}
	say := func(n int, unit string) string {
		if n != 1 {
			unit += "s"
		}
		if future {
			return fmt.Sprintf("in %d %s", n, unit)
		}
		return fmt.Sprintf("%d %s ago", n, unit)
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return say(int(d.Minutes()), "minute")
	case d < 24*time.Hour:
		return say(int(d.Hours()), "hour")
	case d < 48*time.Hour && !future:
		return "yesterday"
	case d < 48*time.Hour:
		return "tomorrow"
	case d < 30*24*time.Hour:
		return say(int(d.Hours()/24), "day")
	}
	return t.Format("2 Jan 2006")
}

// agoPhrase is a date for a sentence: "3 days ago", or "on 2 Jan 2026"
// once relative words stop being useful. Plain text, for snippets.
func agoPhrase(t time.Time) string {
	now := time.Now()
	r := relative(t, now)
	if d := now.Sub(t); d >= 30*24*time.Hour || d <= -30*24*time.Hour {
		return "on " + r
	}
	return r
}

// waitingStatus: a broker in one of these has a reply outstanding.
func waitingStatus(s string) bool {
	switch s {
	case "", "email_sent", "awaiting_response", "check_sent", "check_no_reply":
		return true
	}
	return false
}

// dueChip says when a broker's reply is due: "Reply due in 12 days", or
// "3 days overdue", and its tone.
func dueChip(due, now time.Time) (text, tone string) {
	days := int(math.Ceil(due.Sub(now).Hours() / 24))
	switch {
	case days < 0:
		n := -days
		if n == 1 {
			return "1 day overdue", "error"
		}
		return fmt.Sprintf("%d days overdue", n), "error"
	case days == 0:
		return "Reply due today", "warning"
	case days == 1:
		return "Reply due tomorrow", "warning"
	case days <= 7:
		return fmt.Sprintf("Reply due in %d days", days), "warning"
	}
	return fmt.Sprintf("Reply due in %d days", days), "neutral"
}

// replyDeadlines is each waiting broker's reply deadline, from the same
// evidence report the export and complaint packs use.
func replyDeadlines(report evidence.EvidenceReport) map[string]time.Time {
	out := map[string]time.Time{}
	for _, b := range report.Brokers {
		if !waitingStatus(b.PipelineStatus) {
			continue
		}
		due := b.DeadlineDate
		if strings.HasPrefix(b.PipelineStatus, "check_") && b.CheckDeadlineDate != nil {
			due = b.CheckDeadlineDate
		}
		if due != nil {
			out[b.BrokerID] = *due
		}
	}
	return out
}

// nextStep is one line of the Dashboard's "What's next" list.
type nextStep struct {
	Count             int
	Text, URL, Action string
	Tone              string
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return fmt.Sprintf(many, n)
}

// nextSteps is everything that is waiting on the person, most pressing first.
func (s *Server) nextSteps(cfg *config.Config, p config.NamedProfile) []nextStep {
	if s.historyStore == nil || cfg == nil {
		return nil
	}
	var out []nextStep
	add := func(n int, text, link, action, tone string) {
		if n > 0 {
			out = append(out, nextStep{Count: n, Text: text, URL: link, Action: action, Tone: tone})
		}
	}
	actions, err := s.historyStore.GetActionItems(p.ID)
	if err != nil {
		return nil
	}
	reviews := actions.NeedsReview()
	add(reviews, plural(reviews, "1 reply needs your review", "%d replies need your review"), "/pipeline?view=actions&needs_review=true", "Review", "warning")

	needs := 0
	if latest, err := s.historyStore.LatestRequests(p.ID); err == nil {
		for _, r := range latest {
			if r.PipelineStatus == history.PipelineCheckNeedsYou {
				needs++
			}
		}
	}
	add(needs, plural(needs, "1 broker wants something from you before it answers", "%d brokers want something from you before they answer"), "/pipeline?view=requests&status=check_needs_you", "See what", "warning")

	if ready, err := s.historyStore.ReadyForRemoval(p.ID); err == nil {
		add(len(ready), plural(len(ready), "1 broker is ready for its removal request", "%d brokers are ready for their removal requests"), "/pipeline/advance", "Send removal", "warning")
	}
	forms := len(actions.Forms)
	for _, t := range actions.Tasks {
		if !t.NeedsReview() {
			forms++
		}
	}
	add(forms, plural(forms, "1 form or task to complete", "%d forms or tasks to complete"), "/tasks", "Open", "warning")

	letters, research := 0, 0
	for _, d := range s.dueChecks(cfg, p.ID) {
		if d.Kind == history.DueResearch {
			research++
		} else {
			letters++
		}
	}
	add(letters, plural(letters, "1 reminder or re-check is due", "%d reminders or re-checks are due"), "/pipeline/check", "Send", "neutral")
	add(research, plural(research, "1 site to search again", "%d sites to search again"), "/pipeline/search", "Search", "neutral")

	if _, report, err := s.reportFor(p); err == nil {
		if c := evidence.ComplaintCandidates(report); len(c) > 0 {
			link := "/pipeline?view=actions"
			if len(c) == 1 {
				link = "/complaints/" + url.PathEscape(c[0].BrokerID)
			}
			add(len(c), plural(len(c), "1 broker is past its reply deadline", "%d brokers are past their reply deadline"), link, "Prepare complaint", "error")
		}
	}
	now := time.Now()
	for _, y := range s.dueReminders(p, now) {
		add(1, "Yearly: "+lowerFirst(y.Title), "/tasks#yearly", "Open", "neutral")
	}
	if text, action := backupNudge(cfg, now); text != "" {
		add(1, text, "/settings#backup", action, "neutral")
	}
	return out
}

// toast asks the page for a short confirmation ("Saved") instead of a reload:
// htmx raises a "toast" event from the HX-Trigger header, and layout.html
// shows it in the live region. Only htmx requests read the header.
func toast(w http.ResponseWriter, msg string) { addTrigger(w, "toast", msg) }

// pipelineChanged tells an open Pipeline page to reload its counts and list
// (partials/pipeline-content.html listens for it), e.g. after an inbox scan.
func pipelineChanged(w http.ResponseWriter) { addTrigger(w, "pipeline-changed", true) }

// pipelineChangedAfterSettle is pipelineChanged once the row's own swap is
// done, so a list row's Accept animation (mole designs) plays out first.
func pipelineChangedAfterSettle(w http.ResponseWriter) {
	addTriggerTo(w, "HX-Trigger-After-Settle", "pipeline-changed", true)
}

// addTrigger adds an event to the response's HX-Trigger header, keeping any
// already there, so a toast and a refresh can go together.
func addTrigger(w http.ResponseWriter, name string, value any) {
	addTriggerTo(w, "HX-Trigger", name, value)
}

func addTriggerTo(w http.ResponseWriter, header, name string, value any) {
	events := map[string]any{}
	if cur := w.Header().Get(header); cur != "" {
		_ = json.Unmarshal([]byte(cur), &events)
	}
	events[name] = value
	if b, err := json.Marshal(events); err == nil {
		w.Header().Set(header, string(b))
	}
}

// isHTMX reports whether the request came from htmx (an in-place update).
func isHTMX(r *http.Request) bool { return r.Header.Get("HX-Request") == "true" }

// letterLabel names a letter template for people: "gdpr" is the GDPR
// erasure letter, "access-popia" the POPIA check letter, and so on.
func letterLabel(name string) string {
	switch name {
	case "gdpr":
		return "GDPR erasure letter"
	case "ccpa":
		return "CCPA deletion letter"
	case "generic":
		return "Removal letter"
	case "access-popia":
		return "POPIA check letter"
	case "access-gdpr":
		return "GDPR check letter"
	case "access-generic":
		return "Check letter"
	case "custom":
		return "Your own letter"
	case "":
		return "Letter"
	}
	return name + " letter"
}

// flashCookie carries one confirmation across a redirect; the layout shows it
// as a toast on the next page and clears it.
const flashCookie = "expunge-flash"

func setFlash(w http.ResponseWriter, msg string) {
	http.SetCookie(w, &http.Cookie{Name: flashCookie, Value: url.PathEscape(msg), Path: "/", MaxAge: 60, SameSite: http.SameSiteStrictMode})
}
