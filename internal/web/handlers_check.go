package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/country"
	"github.com/drumandbytes/delistd/internal/email"
	"github.com/drumandbytes/delistd/internal/history"
	emailtmpl "github.com/drumandbytes/delistd/internal/template"
	"github.com/go-chi/chi/v5"
)

// checkRow is one broker on the Run check page, with the letter it would get.
type checkRow struct {
	ID, Name, To, Kind, Subject, Body, Status, OptOutURL string
	LastSent                                             time.Time
	// StatusAt, when set, is shown after Status as a readable date.
	StatusAt          time.Time
	Selected, NoEmail bool
}

// checkPageView is the Run check page: the web side of `send --stage check`.
type checkPageView struct {
	Rows                            []checkRow
	Country, Extra, Region, Error   string
	Manual, DryRun, EmailConfigured bool
	Selectable                      int
}

// checkKind names the law a check letter invokes, for the page and previews.
func checkKind(tmpl string) string {
	switch tmpl {
	case emailtmpl.CheckPOPIA:
		return "POPIA section 23(1)(a)"
	case emailtmpl.CheckGDPR:
		return "GDPR Article 15"
	}
	return "No law named"
}

// checkCandidates is the Run check list: the brokers scoped to the profile's
// country (the CLI's default for --stage check), plus any named in extra or in
// region. Brokers excluded in Settings stay out, as they do for every send.
func (s *Server) checkCandidates(cfg *config.Config, np config.NamedProfile, extra []string, region string) []broker.Broker {
	named := broker.Set(extra)
	region = strings.ToLower(strings.TrimSpace(region))
	var out []broker.Broker
	for _, b := range s.brokers().Select(nil, nil, nil, cfg.Options.ExcludedBrokers, cfg.Options.ExcludedCategories) {
		if b.ScopedTo(np.Country) || named[strings.ToLower(b.ID)] || (region != "" && strings.EqualFold(b.Region, region)) {
			out = append(out, b)
		}
	}
	return out
}

func (s *Server) handleCheckPage(w http.ResponseWriter, r *http.Request) {
	cfg := s.getConfig()
	if cfg == nil || !cfg.HasProfile() {
		http.Redirect(w, r, "/setup", http.StatusFound)
		return
	}
	active := s.activeProfile(r)
	q := r.URL.Query()
	v := checkPageView{
		Country:         country.Display(active.Country),
		Extra:           strings.TrimSpace(q.Get("broker_ids")),
		Region:          strings.ToLower(strings.TrimSpace(q.Get("region"))),
		Error:           q.Get("error"),
		Manual:          cfg.IsManualSend(),
		DryRun:          cfg.Options.DryRun,
		EmailConfigured: cfg.EmailForProfile(active).Configured(),
	}
	var statuses map[string]history.BrokerStatus
	if s.historyStore != nil {
		statuses, _ = s.historyStore.GetBrokerStatusesForStage(active.ID, history.StageCheck)
	}
	due := s.dueChecks(cfg, active.ID)
	for _, b := range s.checkCandidates(cfg, active, splitBrokerIDs(v.Extra), v.Region) {
		tmpl := emailtmpl.CheckTemplateFor(b)
		opts := email.RequestOptions{ReplyTo: cfg.Options.CheckReplyTo(active.Email, b.ID)}
		row := checkRow{ID: b.ID, Name: b.Name, To: b.Email, Kind: checkKind(tmpl), OptOutURL: b.OptOutURL, Status: "Not checked yet"}
		if st, ok := statuses[b.ID]; ok {
			row.LastSent = st.LastSent
			switch st.Status {
			case history.StatusSent:
				row.Status, row.StatusAt = "Check sent", st.LastSent
			case history.StatusFailed:
				row.Status = "Last check failed to send"
			}
		}
		d := due[b.ID]
		switch d.Kind {
		case history.DueReminder:
			row.Status, row.StatusAt = "Reminder due: no reply to the check sent", d.Since
			opts.ReminderOf = d.Since
		case history.DueRecheck:
			row.Status, row.StatusAt = "Re-check due: last answer", d.Since
		}
		if strings.TrimSpace(b.Email) == "" {
			row.NoEmail = true
			row.Status, row.StatusAt = "No email on file: a check needs one", time.Time{}
		} else {
			// Previews use the same render as the send: minimal profile, and
			// the reminder wording when a reminder is due.
			if mail, err := email.RenderRequest(s.tmplEngine, history.StageCheck, tmpl, active.Profile, b, opts); err == nil {
				row.Subject, row.Body = mail.Subject, mail.Body
			}
			_, sent := statuses[b.ID]
			row.Selected = !sent || statuses[b.ID].Status != history.StatusSent || d.Kind == history.DueReminder || d.Kind == history.DueRecheck
			v.Selectable++
		}
		v.Rows = append(v.Rows, row)
	}
	s.renderWithCSRF(w, r, "check.html", map[string]interface{}{"Title": "Run check", "Check": v})
}

// checkPageError sends the browser back to the Run check page with a message.
func checkPageError(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/pipeline/check?error="+url.QueryEscape(msg), http.StatusSeeOther)
}

// handleAPICheckSend is "Send checks": a send job in the check step for the
// brokers ticked on the Run check page, the web side of `send --stage check`.
func (s *Server) handleAPICheckSend(w http.ResponseWriter, r *http.Request) {
	if !s.rateLimiter.Allow("send-all") {
		checkPageError(w, r, "Rate limit exceeded. Please wait a moment before sending more.")
		return
	}
	cfg := s.getConfig()
	if cfg == nil || !cfg.HasProfile() {
		http.Redirect(w, r, "/setup", http.StatusFound)
		return
	}
	active := s.activeProfile(r)
	emailCfg := cfg.EmailForProfile(active)
	switch {
	case cfg.IsManualSend():
		checkPageError(w, r, "Manual send mode is on: send each letter yourself, then press Mark sent.")
		return
	case cfg.Options.DryRun:
		checkPageError(w, r, "Sending is disabled while options.dry_run is true.")
		return
	case !emailCfg.Configured():
		checkPageError(w, r, "Email isn't configured. Set it up in Settings first.")
		return
	}
	limitFormBody(w, r)
	if err := r.ParseForm(); err != nil {
		checkPageError(w, r, "Could not read the form.")
		return
	}
	ids := r.Form["broker_id"]
	if len(ids) == 0 {
		checkPageError(w, r, "Tick at least one broker to check.")
		return
	}
	if unknown := s.brokers().UnknownIDs(ids); len(unknown) > 0 {
		checkPageError(w, r, "Unknown broker IDs: "+strings.Join(unknown, ", "))
		return
	}
	var toSend []BrokerWithStatus
	allowed := map[string]bool{}
	for _, b := range s.checkCandidates(cfg, active, ids, "") {
		allowed[strings.ToLower(b.ID)] = true
	}
	for _, id := range ids {
		b := s.brokers().FindByID(id)
		if !allowed[strings.ToLower(b.ID)] {
			checkPageError(w, r, b.Name+" is excluded in your settings.")
			return
		}
		if strings.TrimSpace(b.Email) == "" {
			checkPageError(w, r, b.Name+" has no email on file, so it can't get a check.")
			return
		}
		toSend = append(toSend, BrokerWithStatus{Broker: *b})
	}

	s.cycleMu.Lock()
	if s.cycleRunning || s.cycleInProgress() {
		s.cycleMu.Unlock()
		checkPageError(w, r, "An automatic run is sending right now. Try again once it finishes.")
		return
	}
	job, created := s.jobManager.CreateIfNoActive(len(toSend), active.ID)
	s.cycleMu.Unlock()
	if !created {
		checkPageError(w, r, "A send job is already in progress.")
		return
	}
	go s.processSendJobForStage(job, toSend, email.NewSMTPSender(emailCfg.SMTP, emailCfg.From), history.StageCheck)

	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"job_id": job.ID, "total": len(toSend)})
		return
	}
	http.Redirect(w, r, "/pipeline?view=requests&status=check_sent", http.StatusSeeOther)
}

// handleAPICheckMarkSent records a check sent by hand, the web side of
// `mark-sent --stage check`.
func (s *Server) handleAPICheckMarkSent(w http.ResponseWriter, r *http.Request) {
	b := s.brokers().FindByID(chi.URLParam(r, "brokerID"))
	if b == nil {
		http.Error(w, "Broker not found", http.StatusNotFound)
		return
	}
	if s.historyStore == nil {
		http.Error(w, "History database not available", http.StatusInternalServerError)
		return
	}
	rec := &history.Record{
		ProfileID:  s.activeProfile(r).ID,
		BrokerID:   b.ID,
		BrokerName: b.Name,
		Email:      b.Email,
		Template:   emailtmpl.CheckTemplateFor(*b),
		Status:     history.StatusSent,
		SentAt:     time.Now(),
		SentMethod: "manual",
		Stage:      history.StageCheck,
	}
	if err := s.historyStore.Add(rec); err != nil {
		http.Error(w, "Failed to record: "+err.Error(), http.StatusInternalServerError)
		return
	}
	toast(w, "Marked the check to "+b.Name+" as sent")
	_, _ = fmt.Fprintf(w, `<span class="chip chip-success">Check sent %s</span>`, when(rec.SentAt))
}
