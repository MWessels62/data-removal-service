package web

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/drumandbytes/delistd/internal/evidence"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/inbox"
)

const pipelinePageSize = 50

type pipelineFilter struct {
	View, Status, Type, Search string
	NeedsReview                bool
	Page                       int
}

func readPipelineFilter(r *http.Request) pipelineFilter {
	q := r.URL.Query()
	f := pipelineFilter{View: q.Get("view"), Status: q.Get("status"), Type: q.Get("type"), Search: strings.TrimSpace(q.Get("q")), NeedsReview: q.Get("needs_review") == "true"}
	if f.View == "" && f.Status != "" {
		f.View = "requests"
	}
	if f.View != "responses" && f.View != "requests" {
		f.View = "actions"
	}
	if f.View != "responses" {
		f.Type = ""
	}
	if f.View != "requests" {
		f.Status = ""
	}
	if f.View == "requests" {
		f.NeedsReview = false
	}
	f.Page, _ = strconv.Atoi(q.Get("page"))
	if f.Page < 1 || f.Page > 1000000 {
		f.Page = 1
	}
	return f
}

func (f pipelineFilter) URL() string {
	q := url.Values{"view": {f.View}}
	if f.Status != "" {
		q.Set("status", f.Status)
	}
	if f.Type != "" {
		q.Set("type", f.Type)
	}
	if f.Search != "" {
		q.Set("q", f.Search)
	}
	if f.NeedsReview {
		q.Set("needs_review", "true")
	}
	if f.Page > 1 {
		q.Set("page", strconv.Itoa(f.Page))
	}
	return "/pipeline?" + q.Encode()
}

type pipelineItem struct {
	BrokerName, BrokerID, Kind, Label, Subject, Snippet, URL, Action, FormURL string
	// Step is "Check" or "Removal" for a request, and empty for anything else.
	Step        string
	At          time.Time
	ID          int64
	NeedsReview bool
	// DueText is a waiting broker's countdown ("Reply due in 12 days", "3 days
	// overdue"), with its tone.
	DueText, DueTone string
	// ReviewID is a reply that can be accepted or dismissed from the list:
	// AcceptLabel names the status Accept would set ("" = Dismiss only).
	// SenderUnverified replies get neither: they need reading first.
	ReviewID         int64
	AcceptLabel      string
	SenderUnverified bool
}
type pipelineCard struct {
	Label, URL string
	Count      int
	Active     bool
}

// pipelineCardGroup is a labelled row of cards, used when the check step is shown.
type pipelineCardGroup struct {
	Label string
	Cards []pipelineCard
}

// Visible is the group's cards worth showing: those with something in them,
// and the one being filtered on. Empty cards only added noise.
func (g pipelineCardGroup) Visible() []pipelineCard { return visibleCards(g.Cards) }

// Total is how many brokers the group's cards hold.
func (g pipelineCardGroup) Total() int {
	n := 0
	for _, c := range g.Cards {
		n += c.Count
	}
	return n
}

func visibleCards(cards []pipelineCard) []pipelineCard {
	var out []pipelineCard
	for _, c := range cards {
		if c.Count > 0 || c.Active {
			out = append(out, c)
		}
	}
	return out
}

// VisibleCards is visibleCards for the flat row of cards.
func (v pipelineView) VisibleCards() []pipelineCard { return visibleCards(v.Cards) }

type pipelineView struct {
	Filter pipelineFilter
	// Cards is every card in display order. Groups is the same cards under
	// their step headings, and is only set when the check step is shown; the
	// page falls back to the flat Cards row otherwise.
	Cards                                                                 []pipelineCard
	Groups                                                                []pipelineCardGroup
	ShowCheck                                                             bool
	ReadyCount                                                            int // brokers on the Ready for Removal card
	Items                                                                 []pipelineItem
	Total, Start, End, Pages                                              int
	PreviousURL, NextURL, ActionsURL, ResponsesURL, RequestsURL, ClearURL string
	Heading, LoadError                                                    string
}

func stepLabel(stage history.Stage) string {
	if stage == history.StageCheck {
		return "Check"
	}
	return "Removal"
}

func pipelineLabel(kind string) string {
	labels := map[string]string{
		"email_sent": "Email sent", "awaiting_response": "Awaiting response", "form_required": "Form required",
		"form_filled": "Form filled", "awaiting_captcha": "Awaiting CAPTCHA", "captcha_solved": "CAPTCHA solved",
		"awaiting_confirmation": "Awaiting confirmation", "confirmed": "Confirmed", "success": "Deletion confirmed",
		"no_data_held": "No data held", "rejected": "Rejected", "failed": "Failed", "pending": "Processing",
		"unknown": "Unknown", "bounced": "Bounced", "manual_form": "Form required", "form": "Form required",
		"confirmation_required": "Confirmation required", "confirm": "Confirmation required", "confirmation": "Confirmation required",
		"captcha": "CAPTCHA", "review": "Needs review",
		"check_sent": "Check sent", "check_needs_you": "Check needs you", "check_holds_data": "Ready for removal",
		"check_not_found": "Not found", "check_no_reply": "No reply",
		"holds_data": "Holds data", "identity_required": "Wants ID",
		"due_reminder": "Reminder due", "due_recheck": "Re-check due", "due_research": "Search again",
	}
	if label, ok := labels[kind]; ok {
		return label
	}
	return strings.ReplaceAll(kind, "_", " ")
}

// responsePreview is plain text, still escaped by html/template. Matching
// snippets let a body-only search explain why a reply was returned.
func responsePreview(body, search string) string {
	text := inbox.PlainText(body)
	runes := []rune(text)
	start := 0
	if search != "" {
		// One rune in, one rune out, so match indexes line up with runes.
		lower := make([]rune, len(runes))
		for i, r := range runes {
			lower[i] = unicode.ToLower(r)
		}
		if at := strings.Index(string(lower), strings.ToLower(search)); at > 0 {
			start = max(0, utf8.RuneCountInString(string(lower)[:at])-55)
		}
	}
	end := min(len(runes), start+220)
	preview := string(runes[start:end])
	if start > 0 {
		preview = "…" + preview
	}
	if end < len(runes) {
		preview += "…"
	}
	return preview
}

func (s *Server) loadPipelineStats(profileID string) (PipelineStats, history.ActionItems, error) {
	var stats PipelineStats
	var actions history.ActionItems
	if s.historyStore == nil {
		return stats, actions, fmt.Errorf("database not available")
	}
	cfg := s.getConfig()
	if cfg != nil {
		s.historyStore.SetCheckSilenceDays(cfg.Options.CheckSilenceDays)
	}
	stages, err := s.historyStore.GetPipelineStats(profileID)
	if err != nil {
		return stats, actions, err
	}
	actions, err = s.historyStore.GetActionItems(profileID)
	if err != nil {
		return stats, actions, err
	}
	stats = PipelineStats{
		EmailSent: stages[history.PipelineEmailSent], AwaitingResponse: stages[history.PipelineAwaitingResponse],
		FormRequired: stages[history.PipelineFormRequired], FormFilled: stages[history.PipelineFormFilled],
		AwaitingCaptcha: stages[history.PipelineAwaitingCaptcha], CaptchaSolved: stages[history.PipelineCaptchaSolved],
		AwaitingConfirmation: stages[history.PipelineAwaitingConfirmation], Confirmed: stages[history.PipelineConfirmed],
		NoData: stages[history.PipelineNoData], Rejected: stages[history.PipelineRejected], Failed: stages[history.PipelineFailed],
		PendingTasks: actions.Total(), NeedsReview: actions.NeedsReview(),
		CheckSent: stages[history.PipelineCheckSent], CheckNeedsYou: stages[history.PipelineCheckNeedsYou],
		CheckHoldsData: stages[history.PipelineCheckHoldsData], CheckNotFound: stages[history.PipelineCheckNotFound],
		CheckNoReply: stages[history.PipelineCheckNoReply],
	}
	stats.ShowCheck = (cfg != nil && cfg.Options.CheckFirst()) ||
		stats.CheckSent+stats.CheckNeedsYou+stats.CheckHoldsData+stats.CheckNotFound+stats.CheckNoReply > 0
	return stats, actions, nil
}

func newPipelineView(f pipelineFilter, stats PipelineStats) pipelineView {
	v := pipelineView{Filter: f, Heading: "Action Required"}
	card := func(label, status string, count int) pipelineCard {
		cf := pipelineFilter{View: "requests", Status: status, Search: f.Search, Page: 1}
		active := f.View == "requests" && f.Status == status
		if status == "actions" || status == "review" {
			cf.View, cf.Status, cf.NeedsReview = "actions", "", status == "review"
			active = f.View == "actions" && f.NeedsReview == cf.NeedsReview
		}
		return pipelineCard{label, cf.URL(), count, active}
	}
	if stats.ShowCheck {
		// "Confirmed" (the broker confirmed the removal) is the last card of
		// the journey, under Outcome beside the other ways it can end.
		v.ShowCheck = true
		v.ReadyCount = stats.CheckHoldsData
		v.Groups = []pipelineCardGroup{
			{"Step 1 · Check", []pipelineCard{
				card("Check Sent", "check_sent", stats.CheckSent), card("Needs You", "check_needs_you", stats.CheckNeedsYou),
				card("Ready for Removal", "check_holds_data", stats.CheckHoldsData), card("No Reply", "check_no_reply", stats.CheckNoReply),
			}},
			{"Step 2 · Removal", []pipelineCard{
				card("Email Sent", "email_sent", stats.EmailSent), card("Awaiting Response", "awaiting_response", stats.AwaitingResponse),
				card("Form Required", "form_required", stats.FormRequired), card("Awaiting Confirm", "awaiting_confirmation", stats.AwaitingConfirmation),
			}},
			{"Outcome", []pipelineCard{
				card("Confirmed", "confirmed", stats.Confirmed), card("No data held", "no_data_held", stats.NoData),
				card("Not Found", "check_not_found", stats.CheckNotFound), card("Rejected", "rejected", stats.Rejected),
			}},
			{"Tasks", []pipelineCard{
				card("Pending Tasks", "actions", stats.PendingTasks), card("Needs Review", "review", stats.NeedsReview),
			}},
		}
		for _, g := range v.Groups {
			v.Cards = append(v.Cards, g.Cards...)
		}
	} else {
		v.Cards = []pipelineCard{
			card("Email Sent", "email_sent", stats.EmailSent), card("Awaiting Response", "awaiting_response", stats.AwaitingResponse),
			card("Form Required", "form_required", stats.FormRequired), card("Awaiting Confirm", "awaiting_confirmation", stats.AwaitingConfirmation),
			card("Confirmed", "confirmed", stats.Confirmed), card("No data held", "no_data_held", stats.NoData), card("Rejected", "rejected", stats.Rejected),
			card("Pending Tasks", "actions", stats.PendingTasks), card("Needs Review", "review", stats.NeedsReview),
		}
	}
	for _, name := range []string{"actions", "responses", "requests"} {
		u := (pipelineFilter{View: name, Search: f.Search, Page: 1}).URL()
		switch name {
		case "actions":
			v.ActionsURL = u
		case "responses":
			v.ResponsesURL = u
		case "requests":
			v.RequestsURL = u
		}
	}
	clear := f
	clear.Search = ""
	clear.Type = ""
	clear.Status = ""
	clear.NeedsReview = false
	clear.Page = 1
	v.ClearURL = clear.URL()
	if f.View == "responses" {
		v.Heading = "Responses"
	}
	if f.View == "requests" {
		v.Heading = "Requests"
		if f.Status != "" {
			v.Heading = pipelineLabel(f.Status)
		}
	}
	if f.NeedsReview {
		v.Heading = "Needs Review"
	}
	return v
}

func (s *Server) pipelineResults(profileID string, f pipelineFilter, stats PipelineStats, actions history.ActionItems) (pipelineView, error) {
	v := newPipelineView(f, stats)
	if s.historyStore == nil {
		return v, fmt.Errorf("database not available")
	}
	if f.View == "responses" {
		responses, total, err := s.historyStore.QueryBrokerResponses(profileID, history.ResponseQuery{Type: f.Type, NeedsReview: f.NeedsReview, Search: f.Search, Limit: pipelinePageSize, Offset: (f.Page - 1) * pipelinePageSize})
		if err != nil {
			return v, err
		}
		v.Total = total
		if f.Page > 1 && (f.Page-1)*pipelinePageSize >= total {
			f.Page = 1
			return s.pipelineResults(profileID, f, stats, actions)
		}
		for _, r := range responses {
			v.Items = append(v.Items, pipelineItem{BrokerName: r.BrokerName, BrokerID: r.BrokerID, Kind: r.ResponseType, Label: pipelineLabel(r.ResponseType), Subject: r.EmailSubject, Snippet: responsePreview(r.EmailBody, f.Search), URL: fmt.Sprintf("/pipeline/responses/%d", r.ID), Action: "Read response", At: r.ReceivedAt, ID: r.ID, NeedsReview: r.NeedsReview})
		}
	} else {
		matches := func(parts ...string) bool {
			return f.Search == "" || strings.Contains(strings.ToLower(strings.Join(parts, " ")), strings.ToLower(f.Search))
		}
		if f.View == "requests" {
			requests, err := s.historyStore.LatestRequests(profileID)
			if err != nil {
				return v, err
			}
			var journeys map[string]string
			if v.ShowCheck {
				all, err := s.historyStore.GetAllRequests(profileID)
				if err != nil {
					return v, err
				}
				journeys = requestJourneys(all)
			}
			var deadlines map[string]time.Time
			if cfg := s.getConfig(); cfg != nil {
				if p, err := cfg.GetProfile(profileID); err == nil {
					if _, report, err := s.reportFor(p); err == nil {
						deadlines = replyDeadlines(report)
					}
				}
			}
			for _, r := range requests {
				if (f.Status != "" && string(r.PipelineStatus) != f.Status) || !matches(r.BrokerName, r.BrokerID, r.Email) {
					continue
				}
				item := pipelineItem{BrokerName: r.BrokerName, BrokerID: r.BrokerID, Kind: string(r.PipelineStatus), Label: pipelineLabel(string(r.PipelineStatus)), Subject: r.Email, Snippet: journeys[r.BrokerID], URL: "/brokers?search=" + url.QueryEscape(r.BrokerName), Action: "View broker", At: r.SentAt, ID: r.ID, Step: stepLabel(r.Stage)}
				// A broker that wants something: its reply says what.
				if r.PipelineStatus == history.PipelineCheckNeedsYou {
					if reply, err := s.historyStore.LatestBrokerResponse(profileID, r.BrokerID); err == nil && reply != nil {
						item.URL, item.Action = fmt.Sprintf("/pipeline/responses/%d", reply.ID), "Read response"
					}
				}
				v.Items = append(v.Items, item)
				if due, ok := deadlines[r.BrokerID]; ok && waitingStatus(string(r.PipelineStatus)) {
					it := &v.Items[len(v.Items)-1]
					it.DueText, it.DueTone = dueChip(due, time.Now())
				}
			}
		} else {
			var matching map[int64]bool
			if f.Search != "" {
				var err error
				matching, err = s.historyStore.MatchingResponseIDs(profileID, f.Search)
				if err != nil {
					return v, err
				}
			}
			for _, form := range actions.Forms {
				if f.NeedsReview || (!matches(form.BrokerName, form.BrokerID, form.EmailSubject) && !matching[form.ResponseID]) {
					continue
				}
				v.Items = append(v.Items, pipelineItem{BrokerName: form.BrokerName, BrokerID: form.BrokerID, Kind: "form", Label: "Form required", Subject: form.EmailSubject, URL: "/tasks#form-" + form.BrokerID, Action: "View form", FormURL: form.FormURL, At: form.DetectedAt, ID: form.ResponseID})
			}
			for _, task := range actions.Tasks {
				review := task.TaskType == history.TaskReview
				if (f.NeedsReview && !review) || !matches(task.BrokerName, task.BrokerID, task.Notes, string(task.TaskType)) {
					continue
				}
				v.Items = append(v.Items, pipelineItem{BrokerName: task.BrokerName, BrokerID: task.BrokerID, Kind: string(task.TaskType), Label: pipelineLabel(string(task.TaskType)), Snippet: responsePreview(task.Notes, f.Search), URL: fmt.Sprintf("/tasks/%d", task.ID), Action: "View task", At: task.CreatedAt, ID: task.ID, NeedsReview: review})
			}
			for _, r := range actions.Reviews {
				if !matches(r.BrokerName, r.BrokerID, r.EmailSubject, r.EmailFrom) && !matching[r.ID] {
					continue
				}
				item := pipelineItem{BrokerName: r.BrokerName, BrokerID: r.BrokerID, Kind: r.ResponseType, Label: pipelineLabel(r.ResponseType), Subject: r.EmailSubject, URL: fmt.Sprintf("/pipeline/responses/%d", r.ID), Action: "Review response", At: r.ReceivedAt, ID: r.ID, NeedsReview: true,
					SenderUnverified: inbox.SenderUnverified(r.SenderAuth)}
				if !item.SenderUnverified {
					item.ReviewID = r.ID
					if stage, err := s.historyStore.StageForReply(profileID, r.BrokerID, r.ReceivedAt); err == nil {
						if status, ok := inbox.ReviewedStatus(stage, r.ResponseType); ok {
							item.AcceptLabel = pipelineLabel(string(status))
						}
					}
				}
				v.Items = append(v.Items, item)
			}
		}
		for _, r := range actions.Checks {
			// Action Required only; the Requests view already lists every broker.
			if f.View == "requests" || f.NeedsReview || !matches(r.BrokerName, r.BrokerID, r.Email) {
				continue
			}
			snippet, link, action := "Its check says it holds data about you. Review its removal letter and send it.", "/pipeline/advance", "Review and send"
			if r.PipelineStatus == history.PipelineCheckNeedsYou {
				snippet = "It wants proof of identity, a form or a portal before it answers. Read its reply and decide."
				link, action = "/brokers?search="+url.QueryEscape(r.BrokerName), "View broker"
				if reply, err := s.historyStore.LatestBrokerResponse(profileID, r.BrokerID); err == nil && reply != nil {
					link, action = fmt.Sprintf("/pipeline/responses/%d", reply.ID), "Read response"
				}
			}
			if result, ok := history.SearchResultFor(r); ok {
				switch {
				case result == history.SearchBlocked:
					snippet = "Your search of its site was blocked (a bot check, CAPTCHA, login or paywall). Search again later, or decide whether to send its removal request anyway."
					link, action = "/pipeline/search#site-"+r.BrokerID, "Search again"
				case strings.TrimSpace(r.Email) == "":
					snippet = "Your search found it lists you. It removes listings through its web form only: use your listing link there, then mark it sent."
					link, action = "/pipeline/search#site-"+r.BrokerID, "Open its form"
				default:
					snippet = "Your search found it lists you. Review its removal letter and send it."
				}
			}
			v.Items = append(v.Items, pipelineItem{BrokerName: r.BrokerName, BrokerID: r.BrokerID, Kind: string(r.PipelineStatus), Label: pipelineLabel(string(r.PipelineStatus)), Subject: r.Email, Snippet: snippet, URL: link, Action: action, At: r.SentAt, ID: r.ID, Step: stepLabel(r.Stage)})
		}
		if v.ShowCheck && f.View != "requests" && !f.NeedsReview {
			for _, d := range s.dueChecks(s.getConfig(), profileID) {
				if !matches(d.BrokerName, d.BrokerID) {
					continue
				}
				item := pipelineItem{BrokerName: d.BrokerName, BrokerID: d.BrokerID, Kind: "due_" + string(d.Kind), Label: pipelineLabel("due_" + string(d.Kind)), At: d.Since, Step: "Check"}
				switch d.Kind {
				case history.DueReminder:
					item.Snippet = "No reply to its check, sent " + agoPhrase(d.Since) + ". One reminder goes out with the next check run."
					item.URL, item.Action = "/pipeline/check?broker_ids="+url.QueryEscape(d.BrokerID), "Send reminder"
				case history.DueRecheck:
					item.Snippet = "Its last answer came " + agoPhrase(d.Since) + ". Brokers re-list people, so it is worth asking again."
					item.URL, item.Action = "/pipeline/check?broker_ids="+url.QueryEscape(d.BrokerID), "Check again"
				case history.DueResearch:
					item.Snippet = "You last searched its site " + agoPhrase(d.Since) + ". Search it again and record what it shows."
					item.URL, item.Action = "/pipeline/search#site-"+d.BrokerID, "Search again"
				}
				v.Items = append(v.Items, item)
			}
		}
		// Brokers past their reply deadline without an answer: a complaint pack.
		if f.View != "requests" && !f.NeedsReview {
			if cfg := s.getConfig(); cfg != nil {
				if p, err := cfg.GetProfile(profileID); err == nil {
					if _, report, err := s.reportFor(p); err == nil {
						for _, b := range evidence.ComplaintCandidates(report) {
							if !matches(b.BrokerName, b.BrokerID) {
								continue
							}
							due := b.DeadlineDate
							if !b.PastDeadline {
								due = b.CheckDeadlineDate
							}
							v.Items = append(v.Items, pipelineItem{BrokerName: b.BrokerName, BrokerID: b.BrokerID, Kind: "complaint", Label: "Past deadline",
								Snippet: "Its reply was due " + agoPhrase(*due) + " and hasn't come. You can complain to the regulator: the pack fills in the form and gathers your evidence.",
								URL:     "/complaints/" + url.PathEscape(b.BrokerID), Action: "Prepare complaint", At: *due})
						}
					}
				}
			}
		}
		sort.SliceStable(v.Items, func(i, j int) bool {
			a, b := v.Items[i], v.Items[j]
			if a.At.Equal(b.At) {
				return a.ID > b.ID
			}
			return a.At.After(b.At)
		})
		v.Total = len(v.Items)
		if f.Page > 1 && (f.Page-1)*pipelinePageSize >= v.Total {
			f.Page = 1
		}
		start := (f.Page - 1) * pipelinePageSize
		v.Items = v.Items[start:min(start+pipelinePageSize, v.Total)]
	}
	v.Filter = f
	v.Pages = max(1, (v.Total+pipelinePageSize-1)/pipelinePageSize)
	if v.Total > 0 {
		v.Start = (f.Page-1)*pipelinePageSize + 1
		v.End = v.Start + len(v.Items) - 1
	}
	if f.Page > 1 {
		prev := f
		prev.Page--
		v.PreviousURL = prev.URL()
	}
	if f.Page < v.Pages {
		next := f
		next.Page++
		v.NextURL = next.URL()
	}
	return v, nil
}

func (s *Server) handlePipeline(w http.ResponseWriter, r *http.Request) {
	cfg := s.getConfig()
	if cfg == nil || !cfg.HasProfile() {
		http.Redirect(w, r, "/setup", http.StatusFound)
		return
	}
	active := s.activeProfile(r)
	f := readPipelineFilter(r)
	stats, actions, err := s.loadPipelineStats(active.ID)
	v := newPipelineView(f, stats)
	if err == nil {
		v, err = s.pipelineResults(active.ID, f, stats, actions)
	}
	if err != nil {
		v.LoadError = "Unable to load pipeline items. Please try again."
	}
	w.Header().Add("Vary", "HX-Request")
	w.Header().Add("Vary", "HX-History-Restore-Request")
	// History restoration needs the full document, not only the list fragment.
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-History-Restore-Request") != "true" {
		w.Header().Set("HX-Push-Url", v.Filter.URL())
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
		}
		s.renderPartial(w, "partials/pipeline-content.html", v)
		return
	}
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
	}
	s.renderWithCSRF(w, r, "pipeline.html", map[string]interface{}{"Title": "Pipeline", "Pipeline": v, "InboxConfigured": cfg.InboxForProfile(active).Enabled})
}

// requestJourneys is the step-by-step line under each request in the Requests
// view, for brokers that have been through the check: every request in order,
// e.g. "Check: Ready for removal 3 Dec → Removal: Email sent 11 Dec".
// all comes oldest first (GetAllRequests).
func requestJourneys(all []history.Record) map[string]string {
	steps := map[string][]string{}
	hasCheck := map[string]bool{}
	for _, r := range all {
		if r.Stage == history.StageCheck {
			hasCheck[r.BrokerID] = true
		}
		status := r.PipelineStatus
		if status == "" {
			status = history.PipelineEmailSent
		}
		when := ""
		if !r.SentAt.IsZero() {
			when = " " + r.SentAt.Format("2 Jan")
		}
		steps[r.BrokerID] = append(steps[r.BrokerID], stepLabel(r.Stage)+": "+pipelineLabel(string(status))+when)
	}
	out := map[string]string{}
	for id, s := range steps {
		if hasCheck[id] {
			if len(s) > 4 {
				s = append([]string{"…"}, s[len(s)-4:]...)
			}
			out[id] = strings.Join(s, " → ")
		}
	}
	return out
}
