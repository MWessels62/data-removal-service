package template

import (
	"bytes"
	"embed"
	"fmt"
	"io"
	"strings"
	"sync"
	"text/template"
	"time"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/country"
)

//go:embed templates/*.tmpl
var embeddedTemplates embed.FS

// EmailData contains all data available to email templates
type EmailData struct {
	// ReplyTo is the address the letter asks the broker to reply to: the
	// profile's email, or a check's plus address.
	ReplyTo string
	// User profile
	FirstName      string
	LastName       string
	FullName       string
	Email          string
	OtherEmails    string // comma-separated additional emails, empty if none
	OtherNames     string // comma-separated name variants, empty if none
	OtherAddresses string // semicolon-separated previous addresses, empty if none
	Address        string
	City           string
	State          string
	ZipCode        string
	Country        string
	Phone          string
	OtherPhones    string // comma-separated additional phone numbers, empty if none
	DateOfBirth    string

	// Broker info
	BrokerName    string
	BrokerEmail   string
	BrokerWebsite string
	BrokerOptOut  string

	// Metadata
	Date     string
	Year     int
	Month    string
	Template string
}

// Email represents a rendered email ready to send
type Email struct {
	Subject string
	Body    string
	// ReplyTo, when set, is the Reply-To header the letter goes out with
	// (a check's plus address, see options.check_plus_address).
	ReplyTo string
}

// Engine handles email template rendering
type Engine struct {
	mu        sync.RWMutex
	templates map[string]*template.Template
	subject   string // subject of the custom template, "" = default
	customLaw string // options.custom_template_law: the law the custom template invokes, "" = unspecified
}

// CustomName is the template name backed by Options.CustomTemplate.
const CustomName = "custom"

// The check letters: a request asking a broker only whether it holds anything
// about you. Each invokes the law that most plausibly binds the broker.
const (
	CheckPOPIA   = "access-popia"   // POPIA section 23(1)(a), for South African brokers
	CheckGDPR    = "access-gdpr"    // GDPR Article 15, for EU brokers
	CheckGeneric = "access-generic" // no law named, for everyone else
)

// CheckTemplates lists the check letters, in the order NewEngine loads them.
var CheckTemplates = []string{CheckPOPIA, CheckGDPR, CheckGeneric}

// IsCheckTemplate reports whether name is one of the check letters.
func IsCheckTemplate(name string) bool {
	for _, t := range CheckTemplates {
		if name == t {
			return true
		}
	}
	return false
}

// CheckTemplateFor picks the check letter for a broker from where it operates:
// POPIA for a broker scoped to South Africa, GDPR for an EU broker, and the
// letter that names no law for everyone else.
func CheckTemplateFor(b broker.Broker) string {
	for _, c := range b.Countries {
		if strings.EqualFold(strings.TrimSpace(c), "ZA") {
			return CheckPOPIA
		}
	}
	if strings.EqualFold(strings.TrimSpace(b.Region), "eu") {
		return CheckGDPR
	}
	return CheckGeneric
}

// NewEngine creates a new template engine
func NewEngine() (*Engine, error) {
	e := &Engine{
		templates: make(map[string]*template.Template),
	}

	templateNames := append([]string{"gdpr", "ccpa", "generic"}, CheckTemplates...)
	for _, name := range templateNames {
		content, err := embeddedTemplates.ReadFile("templates/" + name + ".tmpl")
		if err != nil {
			return nil, fmt.Errorf("failed to read embedded template %s: %w", name, err)
		}

		tmpl, err := template.New(name).Parse(string(content))
		if err != nil {
			return nil, fmt.Errorf("failed to parse template %s: %w", name, err)
		}

		e.templates[name] = tmpl
	}

	return e, nil
}

// ParseCustom splits an optional leading "Subject: ..." line off body and
// parses the rest as a template.
func ParseCustom(body string) (*template.Template, string, error) {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	subject := ""
	if first, rest, _ := strings.Cut(body, "\n"); strings.HasPrefix(strings.ToLower(first), "subject:") {
		subject = strings.TrimSpace(first[len("subject:"):])
		body = strings.TrimLeft(rest, "\n")
	}
	if strings.TrimSpace(body) == "" {
		return nil, "", fmt.Errorf("template body is empty")
	}
	tmpl, err := template.New(CustomName).Option("missingkey=error").Parse(body)
	if err != nil {
		return nil, "", fmt.Errorf("invalid template: %w", err)
	}
	return tmpl, subject, nil
}

// CheckCustom reports whether body parses and renders (so a bad field name
// fails here, not at send time).
func CheckCustom(body string) error {
	tmpl, _, err := ParseCustom(body)
	if err != nil {
		return err
	}
	return tmpl.Execute(io.Discard, EmailData{})
}

// SetCustom installs (or, with an empty body, removes) the custom template.
func (e *Engine) SetCustom(body string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if strings.TrimSpace(body) == "" {
		delete(e.templates, CustomName)
		e.subject = ""
		return nil
	}
	tmpl, subject, err := ParseCustom(body)
	if err != nil {
		return err
	}
	e.templates[CustomName], e.subject = tmpl, subject
	return nil
}

// UseConfig registers cfg's custom template, if it has one, and remembers
// which law it says it invokes (see CustomLaw).
func (e *Engine) UseConfig(cfg *config.Config) error {
	if cfg == nil {
		return nil
	}
	e.mu.Lock()
	e.customLaw = strings.ToLower(strings.TrimSpace(cfg.Options.CustomTemplateLaw))
	e.mu.Unlock()
	return e.SetCustom(cfg.Options.CustomTemplate)
}

// CustomLaw returns the law the custom template invokes ("popia", "gdpr" or
// "ccpa"), or "" when the config doesn't say. The evidence report uses it to
// cite the right law for requests sent with the custom template.
func (e *Engine) CustomLaw() string {
	if e == nil {
		return ""
	}
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.customLaw
}

// RenderCheck renders a check: the same as Render, but always with the
// minimal profile (name, other names, email), whatever the template asks for.
// Every check, sent or previewed, goes through here.
func (e *Engine) RenderCheck(templateName string, profile config.Profile, b broker.Broker) (*Email, error) {
	return e.RenderCheckWith(templateName, profile, b, "", time.Time{})
}

// RenderCheckWith is RenderCheck with a reply address (a plus address; ""
// keeps the profile's email) and, for the one reminder, the date of the
// unanswered check (zero for a first check).
func (e *Engine) RenderCheckWith(templateName string, profile config.Profile, b broker.Broker, replyTo string, reminderOf time.Time) (*Email, error) {
	mail, err := e.render(templateName, profile.Minimal(), b, replyTo)
	if err != nil {
		return nil, err
	}
	if replyTo != "" {
		mail.ReplyTo = replyTo
	}
	if !reminderOf.IsZero() {
		mail.Subject = "Reminder: " + mail.Subject
		mail.Body = fmt.Sprintf("I sent you the request below on %s and have not had a reply. Please answer it.\n\n", reminderOf.Format("2 January 2006")) + mail.Body
	}
	return mail, nil
}

// RenderCheckReminder is the one reminder for a check that went unanswered:
// the same letter, with the minimal profile, marked as a reminder of the one
// sent on firstSent.
func (e *Engine) RenderCheckReminder(templateName string, profile config.Profile, b broker.Broker, firstSent time.Time) (*Email, error) {
	return e.RenderCheckWith(templateName, profile, b, "", firstSent)
}

// RenderMinimal renders a removal request with your name and email only
// (options.unverifiable_brokers: minimal).
func (e *Engine) RenderMinimal(templateName string, profile config.Profile, b broker.Broker) (*Email, error) {
	return e.Render(templateName, profile.Minimal(), b)
}

// Render generates an email from a template
func (e *Engine) Render(templateName string, profile config.Profile, b broker.Broker) (*Email, error) {
	return e.render(templateName, profile, b, "")
}

// render is Render with the address the letter asks the broker to reply to
// ("" = the profile's email).
func (e *Engine) render(templateName string, profile config.Profile, b broker.Broker, replyTo string) (*Email, error) {
	if replyTo == "" {
		replyTo = profile.Email
	}
	e.mu.RLock()
	tmpl, ok := e.templates[templateName]
	customSubject := e.subject
	e.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unknown template: %s", templateName)
	}

	now := time.Now()
	data := EmailData{
		FirstName:      profile.FirstName,
		LastName:       profile.LastName,
		FullName:       profile.FullName(),
		Email:          profile.Email,
		ReplyTo:        replyTo,
		OtherEmails:    strings.Join(profile.AdditionalEmails, ", "),
		OtherNames:     strings.Join(profile.NameVariants, ", "),
		OtherAddresses: strings.Join(profile.PreviousAddresses, "; "),
		Address:        profile.Address,
		City:           profile.City,
		State:          profile.State,
		ZipCode:        profile.ZipCode,
		Country:        country.Display(profile.Country),
		Phone:          profile.Phone,
		OtherPhones:    strings.Join(profile.AdditionalPhones, ", "),
		DateOfBirth:    profile.DateOfBirth,
		BrokerName:     b.Name,
		BrokerEmail:    b.Email,
		BrokerWebsite:  b.Website,
		BrokerOptOut:   b.OptOutURL,
		Date:           now.Format("January 2, 2006"),
		Year:           now.Year(),
		Month:          now.Format("January"),
		Template:       templateName,
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("failed to render template: %w", err)
	}

	subject := e.getSubject(templateName, b.Name)
	if templateName == CustomName && customSubject != "" {
		subject = customSubject
	}

	return &Email{
		Subject: subject,
		Body:    buf.String(),
	}, nil
}

func (e *Engine) getSubject(templateName, brokerName string) string {
	switch templateName {
	case "gdpr":
		return "GDPR Data Erasure Request - Article 17 Right to Erasure"
	case "ccpa":
		return "CCPA Data Deletion Request - Right to Delete Personal Information"
	case CheckPOPIA:
		return "POPIA section 23(1)(a) request: please confirm whether you hold my personal information"
	case CheckGDPR:
		return "GDPR Article 15 request: please confirm whether you process my personal data"
	case CheckGeneric:
		return "Request: please confirm whether you hold personal information about me"
	default:
		return "Personal Data Removal Request"
	}
}
