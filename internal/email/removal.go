package email

import (
	"context"
	"fmt"
	"time"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/template"
)

// SendRemoval renders the removal request for b, sends it from `from`, and
// returns the history record for the attempt (sent or failed) for the caller
// to store. A render failure returns an error and no record: nothing was
// attempted.
func SendRemoval(ctx context.Context, s *SMTPSender, eng *template.Engine, tmpl string, np config.NamedProfile, from string, b broker.Broker) (*history.Record, error) {
	return SendRequest(ctx, s, eng, history.StageRemove, tmpl, np, from, b)
}

// SendCheck sends the check for b: the letter that only asks whether the
// broker holds anything, chosen by template.CheckTemplateFor and rendered with
// the minimal profile. Like SendRemoval, the caller stores the record.
func SendCheck(ctx context.Context, s *SMTPSender, eng *template.Engine, np config.NamedProfile, from string, b broker.Broker) (*history.Record, error) {
	return SendRequest(ctx, s, eng, history.StageCheck, template.CheckTemplateFor(b), np, from, b)
}

// RequestOptions vary how a request is written. The zero value is the
// ordinary letter for the step.
type RequestOptions struct {
	// ReminderOf, for a check, makes it the reminder of the check sent then.
	ReminderOf time.Time
	// Minimal, for a removal request, renders it with your name and email
	// only (options.unverifiable_brokers: minimal).
	Minimal bool
	// ReplyTo, for a check, is the plus address it asks the broker to reply
	// to and sets as Reply-To (options.check_plus_address).
	ReplyTo string
}

// RenderRequest renders the request for b in this step: every send, preview
// and hand-send goes through it. A check always uses the minimal profile.
func RenderRequest(eng *template.Engine, stage history.Stage, tmpl string, p config.Profile, b broker.Broker, opts RequestOptions) (*template.Email, error) {
	switch {
	case stage == history.StageCheck:
		return eng.RenderCheckWith(tmpl, p, b, opts.ReplyTo, opts.ReminderOf)
	case opts.Minimal:
		return eng.RenderMinimal(tmpl, p, b)
	}
	return eng.Render(tmpl, p, b)
}

// SendRequest is the one send path behind SendRemoval and SendCheck. A check
// is always rendered with the minimal profile, so whatever tmpl contains it
// cannot carry an address, phone number or date of birth.
func SendRequest(ctx context.Context, s *SMTPSender, eng *template.Engine, stage history.Stage, tmpl string, np config.NamedProfile, from string, b broker.Broker) (*history.Record, error) {
	return SendRequestWith(ctx, s, eng, stage, tmpl, np, from, b, RequestOptions{})
}

// SendRequestWith is SendRequest with options: a check reminder, or a
// removal request with the minimal profile.
func SendRequestWith(ctx context.Context, s *SMTPSender, eng *template.Engine, stage history.Stage, tmpl string, np config.NamedProfile, from string, b broker.Broker, opts RequestOptions) (*history.Record, error) {
	if stage == "" {
		stage = history.StageRemove
	}
	rendered, err := RenderRequest(eng, stage, tmpl, np.Profile, b, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to render template: %w", err)
	}
	result := s.Send(ctx, Message{To: b.Email, From: from, Subject: rendered.Subject, Body: rendered.Body, ReplyTo: rendered.ReplyTo})

	record := &history.Record{
		ProfileID:      np.ID,
		BrokerID:       b.ID,
		BrokerName:     b.Name,
		Email:          b.Email,
		Template:       tmpl,
		SentAt:         time.Now(),
		Status:         history.StatusSent,
		MessageID:      result.MessageID,
		Stage:          stage,
		MinimalProfile: stage == history.StageRemove && opts.Minimal,
	}
	if !result.Success {
		record.Status = history.StatusFailed
		record.Error = "unknown error"
		if result.Error != nil {
			record.Error = result.Error.Error()
		}
	}
	return record, nil
}
