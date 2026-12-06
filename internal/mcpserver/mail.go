package mcpserver

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/email"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/inbox"
	"github.com/drumandbytes/delistd/internal/schedule"
	"github.com/drumandbytes/delistd/internal/template"
)

func (s *Service) scan(ctx context.Context, _ emptyInput) (map[string]any, error) {
	cfg, p, db, err := s.load()
	if err != nil {
		return nil, err
	}
	if s.demo != nil {
		return map[string]any{"demo": true, "new_replies": 0, "note": "Demo tasks are preloaded; no real mailbox is accessed."}, nil
	}
	ic := cfg.InboxForProfile(p)
	if !ic.Enabled || ic.Server == "" {
		return nil, fmt.Errorf("configure Inbox Monitoring in Delistd's existing Settings page")
	}
	ic.AutoArchive = false
	monitor := inbox.NewMonitor(ic, db.Brokers)
	if err := monitor.Connect(ctx); err != nil {
		return nil, fmt.Errorf("inbox connection failed; check Delistd's mail settings")
	}
	defer func() { _ = monitor.Disconnect() }()
	emails, err := monitor.FetchBrokerEmails(ctx, 30)
	if err != nil {
		return nil, fmt.Errorf("could not fetch broker replies")
	}
	added := 0
	for i := range emails {
		owner, err := s.store.ResolveProfileForBroker(emails[i].BrokerID)
		if err != nil {
			return nil, err
		}
		if owner != p.ID {
			continue
		}
		_, outcome, err := inbox.RecordReplyForProfile(s.store, &emails[i], p.ID, false)
		if err != nil {
			return nil, err
		}
		if outcome == inbox.ReplyNew {
			added++
		}
	}
	return map[string]any{"new_replies": added, "profile_id": p.ID}, nil
}

// stageOf reads a tool's stage argument: "" or "remove" for the removal
// request, "check" for the check.
func stageOf(s string) (history.Stage, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "remove", "removal":
		return history.StageRemove, nil
	case "check":
		return history.StageCheck, nil
	}
	return "", fmt.Errorf("stage must be remove or check")
}

// emailScope is the action-journal subject for one email: removal requests
// keep their original "send:" subject, checks get their own.
func emailScope(stage history.Stage, brokerID string) string {
	if stage == history.StageCheck {
		return "check:" + brokerID
	}
	return "send:" + brokerID
}

func (s *Service) send(ctx context.Context, in sendInput) (map[string]any, error) {
	return s.sendEmail(ctx, in.BatchID, in.BrokerID, history.StageRemove)
}

// sendCheck is send_check: one approved check, through the same path.
func (s *Service) sendCheck(ctx context.Context, in checkInput) (map[string]any, error) {
	return s.sendEmail(ctx, in.BatchID, in.BrokerID, history.StageCheck)
}

func (s *Service) sendEmail(ctx context.Context, batchID, brokerID string, stage history.Stage) (map[string]any, error) {
	p, err := s.authorize(batchID)
	if err != nil {
		return nil, err
	}
	approved, what := p.Brokers, "email"
	if stage == history.StageCheck {
		approved, what = p.Checks, "check"
	}
	b, ok := approved[brokerID]
	if !ok {
		return nil, fmt.Errorf("broker is outside the approved %s batch", what)
	}
	if s.demo != nil {
		return map[string]any{"demo": true, "sent": false, "note": "The demo does not send email."}, nil
	}
	if p.Config.IsManualSend() {
		return nil, fmt.Errorf("manual send mode is enabled; use Delistd's existing draft/email UI")
	}
	if p.Config.Options.DryRun {
		return map[string]any{"dry_run": true, "sent": false}, nil
	}
	// same lock as scheduled cycles and other MCP senders
	release, ok, err := schedule.TryLock(filepath.Dir(s.opts.ConfigPath))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("another send cycle is running")
	}
	defer release()
	// Each step has its own history: a check doesn't start the removal cooldown.
	last, err := s.store.LastSuccessfulSendTimesForStage(p.Profile.ID, stage)
	if err != nil {
		return nil, err
	}
	// A check goes once, then again only when it is due a reminder or a
	// re-check (history.DueChecks), as it does from the CLI and web UI.
	var opts email.RequestOptions
	if stage == history.StageCheck && !last[b.ID].IsZero() {
		due, dueOpts, err := s.checkDue(p.Config, p.Profile.ID, b.ID)
		if err != nil {
			return nil, err
		}
		if due.Kind != history.DueReminder && due.Kind != history.DueRecheck {
			return map[string]any{"sent": false, "skipped": "already checked"}, nil
		}
		opts = dueOpts
	}
	if stage == history.StageCheck {
		opts.ReplyTo = p.Config.Options.CheckReplyTo(p.Profile.Email, b.ID)
	}
	if stage == history.StageRemove && !last[b.ID].IsZero() && time.Since(last[b.ID]) < history.ResendCooldown {
		return map[string]any{"sent": false, "skipped": "cooldown"}, nil
	}
	count, err := s.store.CountSentSince(p.Profile.ID, time.Now().Add(-24*time.Hour))
	if err != nil {
		return nil, err
	}
	if count >= p.Config.Options.DailySendLimit {
		return map[string]any{"sent": false, "skipped": "daily limit"}, nil
	}
	if wait := time.Until(p.LastSend.Add(time.Duration(p.Config.Options.RateLimitMs) * time.Millisecond)); wait > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
	}
	engine, err := template.NewEngine()
	if err != nil {
		return nil, err
	}
	if err := engine.UseConfig(p.Config); err != nil {
		return nil, err
	}
	ec := p.Config.EmailForProfile(p.Profile)
	if !ec.Configured() {
		return nil, fmt.Errorf("configure email in Delistd's Settings")
	}
	sender := email.NewSMTPSender(ec.SMTP, ec.From)
	// count bounces too: a new send must not collide with an accepted message later marked bounced
	status, err := s.store.GetBrokerStatusForStage(p.Profile.ID, b.ID, stage)
	if err != nil {
		return nil, err
	}
	key := digest(status)
	if stage == history.StageCheck {
		// A first check and a first removal request have the same status, so
		// the step goes into the key or they would share one journal entry.
		key = digest(struct {
			Stage  history.Stage
			Status history.BrokerStatus
		}{stage, status})
	}
	scope := emailScope(stage, b.ID)
	if err := s.store.ClaimAutomationAction(p.Profile.ID, key, scope); err != nil {
		attempts, readErr := s.store.GetAutomationAttempts(p.Profile.ID, scope)
		if readErr != nil {
			return nil, readErr
		}
		return map[string]any{"sent": false, "needs_user": err.Error(), "attempts": attempts}, nil
	}
	tmpl := p.Config.Options.Template
	if stage == history.StageCheck {
		tmpl = template.CheckTemplateFor(b)
	}
	record, err := email.SendRequestWith(ctx, sender, engine, stage, tmpl, p.Profile, ec.From, b, opts)
	p.LastSend = time.Now()
	if err != nil {
		return nil, err
	}
	if err := s.store.Add(record); err != nil {
		return nil, fmt.Errorf("email may have been sent but history could not be saved; review before retrying: %w", err)
	}
	state, note := "submitted", "SMTP accepted the removal request; awaiting the broker's reply."
	if stage == history.StageCheck {
		note = "SMTP accepted the check; awaiting the broker's reply."
		if !opts.ReminderOf.IsZero() {
			note = "SMTP accepted the reminder for the unanswered check; awaiting the broker's reply."
		}
	}
	if record.Status != history.StatusSent {
		state, note = "unknown", "Email delivery is uncertain. Review before retrying."
	}
	if err := s.store.FinishAutomationAction(p.Profile.ID, key, state, note); err != nil {
		return nil, err
	}
	return map[string]any{"sent": record.Status == history.StatusSent, "outcome": state, "note": note, "action_key": key}, nil
}

// checkDue is the broker's due check item and the letter options it calls
// for: the reminder wording when a reminder is due.
func (s *Service) checkDue(cfg *config.Config, profileID, brokerID string) (history.Due, email.RequestOptions, error) {
	due, err := s.store.DueChecks(profileID, history.DueSettings{
		SilenceDays:  cfg.Options.CheckSilenceDays,
		NotFoundDays: cfg.Options.RecheckNotFoundDays(),
		NoDataDays:   cfg.Options.RecheckNoDataDays(),
		Reminders:    cfg.Options.CheckReminderOn(),
	}, time.Now())
	if err != nil {
		return history.Due{}, email.RequestOptions{}, err
	}
	d := history.DueByBroker(due)[brokerID]
	var opts email.RequestOptions
	if d.Kind == history.DueReminder {
		opts.ReminderOf = d.Since
	}
	return d, opts, nil
}
