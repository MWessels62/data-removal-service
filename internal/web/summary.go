package web

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/email"
	"github.com/drumandbytes/delistd/internal/history"
)

// SummaryEvery is how often the summary email goes out.
const SummaryEvery = 7 * 24 * time.Hour

// summaryStateFile, beside config.yaml, records when each profile's summary
// last went out.
const summaryStateFile = "summary-state.json"

// Summary is the weekly email to yourself.
type Summary struct {
	Subject, Body string
	Waiting       int // things that need you
}

// BuildSummary writes the weekly summary for a profile: the Dashboard's
// "What's next" list plus the week's numbers. It names no broker and no
// person, since it can sit in an inbox or show on a locked phone.
func (s *Server) BuildSummary(p config.NamedProfile, now time.Time) Summary {
	cfg := s.getConfig()
	steps := s.nextSteps(cfg, p)
	waiting := 0
	var b strings.Builder
	b.WriteString("Hi,\n\nHere is your " + AppName + " week, up to " + now.Format("Monday 2 January 2006") + ".\n\n")
	if len(steps) == 0 {
		b.WriteString("Nothing needs you right now. Brokers usually reply within 1 to 30 days; anything that comes in will be listed here next week.\n")
	} else {
		b.WriteString("Waiting on you:\n")
		for _, st := range steps {
			waiting += st.Count
			b.WriteString("  - " + st.Text + "\n")
		}
	}

	weekAgo := now.Add(-SummaryEvery)
	replies, sent := 0, 0
	if s.historyStore != nil {
		if rs, err := s.historyStore.GetBrokerResponses(p.ID, "", false, 1000); err == nil {
			for _, r := range rs {
				if r.ReceivedAt.After(weekAgo) {
					replies++
				}
			}
		}
		if reqs, err := s.historyStore.GetAllRequests(p.ID); err == nil {
			for _, r := range reqs {
				if r.Status == history.StatusSent && r.SentAt.After(weekAgo) {
					sent++
				}
			}
		}
	}
	fmt.Fprintf(&b, "\nThis week: %s and %s.\n", plural(replies, "1 reply arrived", "%d replies arrived"), plural(sent, "1 request was sent", "%d requests were sent"))
	b.WriteString("\nOpen " + AppName + " (delistd serve) to act on these.\n\n" +
		"You get this because the weekly summary is on: Settings > Sending > Automation. Turn it off there.\n")

	subject := AppName + " weekly summary: nothing needs you"
	if waiting > 0 {
		subject = AppName + " weekly summary: " + plural(waiting, "1 thing needs you", "%d things need you")
	}
	return Summary{Subject: subject, Body: b.String(), Waiting: waiting}
}

// SendSummary emails a profile's summary from its mail account to that
// same address.
func (s *Server) SendSummary(ctx context.Context, p config.NamedProfile, now time.Time) error {
	cfg := s.getConfig()
	if cfg == nil {
		return fmt.Errorf("finish setup first")
	}
	if cfg.Options.DryRun {
		return fmt.Errorf("options.dry_run is on, so no email is sent")
	}
	ec := cfg.EmailForProfile(p)
	if ec.From == "" {
		return fmt.Errorf("no sending address is set up")
	}
	sum := s.BuildSummary(p, now)
	res := email.NewSMTPSender(ec.SMTP, ec.From).Send(ctx, email.Message{To: ec.From, From: ec.From, Subject: sum.Subject, Body: sum.Body})
	if !res.Success {
		return fmt.Errorf("could not send the summary: %w", res.Error)
	}
	return nil
}

// SummaryDue reports whether a profile's summary is due: never sent, or
// sent a week or more ago.
func SummaryDue(configDir, profileID string, now time.Time) bool {
	last, ok := loadSummaryState(configDir)[profileID]
	return !ok || now.Sub(last) >= SummaryEvery-time.Hour // an hour's slack for 6-hourly runs
}

// MarkSummarySent records that a profile's summary went out.
func MarkSummarySent(configDir, profileID string, at time.Time) error {
	st := loadSummaryState(configDir)
	st[profileID] = at
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(configDir, summaryStateFile), data, 0o600)
}

func loadSummaryState(configDir string) map[string]time.Time {
	st := map[string]time.Time{}
	if data, err := os.ReadFile(filepath.Join(configDir, summaryStateFile)); err == nil {
		_ = json.Unmarshal(data, &st)
	}
	return st
}
