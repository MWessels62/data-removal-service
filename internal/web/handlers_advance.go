package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/drumandbytes/delistd/internal/email"
	"github.com/drumandbytes/delistd/internal/history"
)

// advanceRow is one Ready-for-removal broker, with the full letter it would get.
type advanceRow struct {
	ID, Name, To, Subject, Body string
	// FormOnly is a broker with no email on file (a people-search site your
	// own search found): it gets its web form and Mark sent, not a checkbox.
	FormOnly           bool
	OptOutURL, Listing string
}

// advancePageView is the web side of `delistd advance`.
type advancePageView struct {
	Rows                            []advanceRow
	Extra                           []string
	Error                           string
	Manual, DryRun, EmailConfigured bool
}

func (s *Server) handleAdvancePage(w http.ResponseWriter, r *http.Request) {
	cfg := s.getConfig()
	if cfg == nil || !cfg.HasProfile() {
		http.Redirect(w, r, "/setup", http.StatusFound)
		return
	}
	active := s.activeProfile(r)
	v := advancePageView{
		Extra:           active.ExtraDisclosed(),
		Error:           r.URL.Query().Get("error"),
		Manual:          cfg.IsManualSend(),
		DryRun:          cfg.Options.DryRun,
		EmailConfigured: cfg.EmailForProfile(active).Configured(),
	}
	if s.historyStore != nil {
		ready, _ := s.historyStore.ReadyForRemoval(active.ID)
		for _, rec := range ready {
			row := advanceRow{ID: rec.BrokerID, Name: rec.BrokerName, To: rec.Email, Listing: rec.ListingURL}
			if b := s.brokers().FindByID(rec.BrokerID); b != nil {
				row.To, row.OptOutURL = b.Email, b.OptOutURL
				if strings.TrimSpace(b.Email) == "" {
					row.FormOnly = true
					v.Rows = append(v.Rows, row)
					continue
				}
				if mail, err := s.tmplEngine.Render(cfg.Options.Template, active.Profile, *b); err == nil {
					row.Subject, row.Body = mail.Subject, mail.Body
				}
			}
			v.Rows = append(v.Rows, row)
		}
	}
	s.renderWithCSRF(w, r, "advance.html", map[string]interface{}{"Title": "Send removal requests", "Advance": v})
}

func advancePageError(w http.ResponseWriter, r *http.Request, msg string) {
	http.Redirect(w, r, "/pipeline/advance?error="+url.QueryEscape(msg), http.StatusSeeOther)
}

// handleAPIAdvance sends removal requests to the ticked Ready-for-removal
// brokers, as a background job. Only brokers that are Ready can be sent here:
// this is the approval the check-first flow waits for.
func (s *Server) handleAPIAdvance(w http.ResponseWriter, r *http.Request) {
	if !s.rateLimiter.Allow("send-all") {
		advancePageError(w, r, "Rate limit exceeded. Please wait a moment before sending more.")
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
		advancePageError(w, r, "Manual send mode is on: send each letter yourself, then press Mark sent.")
		return
	case cfg.Options.DryRun:
		advancePageError(w, r, "Sending is disabled while options.dry_run is true.")
		return
	case !emailCfg.Configured():
		advancePageError(w, r, "Email isn't configured. Set it up in Settings first.")
		return
	case s.historyStore == nil:
		advancePageError(w, r, "History database not available.")
		return
	}
	limitFormBody(w, r)
	if err := r.ParseForm(); err != nil {
		advancePageError(w, r, "Could not read the form.")
		return
	}
	ids := r.Form["broker_id"]
	if len(ids) == 0 {
		advancePageError(w, r, "Tick at least one broker.")
		return
	}
	ready, err := s.historyStore.ReadyForRemoval(active.ID)
	if err != nil {
		advancePageError(w, r, "Could not read the pipeline.")
		return
	}
	isReady := map[string]bool{}
	for _, rec := range ready {
		isReady[strings.ToLower(rec.BrokerID)] = true
	}
	var toSend []BrokerWithStatus
	for _, id := range ids {
		b := s.brokers().FindByID(id)
		if b == nil || !isReady[strings.ToLower(id)] {
			advancePageError(w, r, id+" is not Ready for removal.")
			return
		}
		if strings.TrimSpace(b.Email) == "" {
			advancePageError(w, r, b.Name+" has no email on file; use its web form.")
			return
		}
		toSend = append(toSend, BrokerWithStatus{Broker: *b})
	}

	s.cycleMu.Lock()
	if s.cycleRunning || s.cycleInProgress() {
		s.cycleMu.Unlock()
		advancePageError(w, r, "An automatic run is sending right now. Try again once it finishes.")
		return
	}
	job, created := s.jobManager.CreateIfNoActive(len(toSend), active.ID)
	s.cycleMu.Unlock()
	if !created {
		advancePageError(w, r, "A send job is already in progress.")
		return
	}
	go s.processSendJobForStage(job, toSend, email.NewSMTPSender(emailCfg.SMTP, emailCfg.From), history.StageRemove)

	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"job_id": job.ID, "total": len(toSend)})
		return
	}
	http.Redirect(w, r, "/pipeline?view=requests&status=email_sent", http.StatusSeeOther)
}
