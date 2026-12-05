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

// SendRequest is the one send path behind SendRemoval and SendCheck. A check
// is always rendered with the minimal profile, so whatever tmpl contains it
// cannot carry an address, phone number or date of birth.
func SendRequest(ctx context.Context, s *SMTPSender, eng *template.Engine, stage history.Stage, tmpl string, np config.NamedProfile, from string, b broker.Broker) (*history.Record, error) {
	if stage == "" {
		stage = history.StageRemove
	}
	render := eng.Render
	if stage == history.StageCheck {
		render = eng.RenderCheck
	}
	rendered, err := render(tmpl, np.Profile, b)
	if err != nil {
		return nil, fmt.Errorf("failed to render template: %w", err)
	}
	result := s.Send(ctx, Message{To: b.Email, From: from, Subject: rendered.Subject, Body: rendered.Body})

	record := &history.Record{
		ProfileID:  np.ID,
		BrokerID:   b.ID,
		BrokerName: b.Name,
		Email:      b.Email,
		Template:   tmpl,
		SentAt:     time.Now(),
		Status:     history.StatusSent,
		MessageID:  result.MessageID,
		Stage:      stage,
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
