package email

import (
	"fmt"
	"net/mail"
	"strings"
)

type Message struct {
	To      string
	From    string
	Subject string
	Body    string
	ReplyTo string // optional Reply-To header
	// HTML is an optional HTML version of Body. When set, the message is
	// multipart/alternative and Body stays as the plain-text part, for
	// mail apps that don't show HTML.
	HTML string
}

type Result struct {
	Success   bool
	MessageID string
	Error     error
}

// ValidateEmail checks for injection characters and RFC 5322 compliance
func ValidateEmail(email string) error {
	if strings.ContainsAny(email, "\r\n,;") {
		return fmt.Errorf("email contains invalid characters")
	}
	if _, err := mail.ParseAddress(email); err != nil {
		return fmt.Errorf("invalid email format: %w", err)
	}
	return nil
}

func validateMessage(msg Message) error {
	if err := ValidateEmail(msg.From); err != nil {
		return fmt.Errorf("invalid sender: %w", err)
	}
	if err := ValidateEmail(msg.To); err != nil {
		return fmt.Errorf("invalid recipient: %w", err)
	}
	return nil
}
