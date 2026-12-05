// Package evidence builds the per-profile evidence report (every removal
// request and reply, deadlines, the supervisory authority) shared by
// `delistd export` and the web UI's export download.
package evidence

import (
	"fmt"
	"github.com/drumandbytes/delistd/internal/country"
	"html/template"
	"sort"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/dpa"
	"github.com/drumandbytes/delistd/internal/history"
	emailtmpl "github.com/drumandbytes/delistd/internal/template"
)

// ---- report model ----

type EvidenceReport struct {
	GeneratedAt time.Time        `json:"generated_at"`
	ProfileID   string           `json:"profile_id"`
	Subject     DataSubject      `json:"data_subject"`
	Brokers     []BrokerEvidence `json:"brokers"`
	Summary     EvidenceSummary  `json:"summary"`
	// Authority is the supervisory authority for the data subject's country,
	// when it could be resolved - the place to lodge an Art. 77 complaint.
	Authority *dpa.Authority `json:"supervisory_authority,omitempty"`
}

type DataSubject struct {
	FullName          string   `json:"full_name"`
	Email             string   `json:"email"`
	DateOfBirth       string   `json:"date_of_birth,omitempty"`
	Phone             string   `json:"phone,omitempty"`
	Address           string   `json:"address,omitempty"`
	NameVariants      []string `json:"name_variants,omitempty"`
	AdditionalEmails  []string `json:"additional_emails,omitempty"`
	AdditionalPhones  []string `json:"additional_phones,omitempty"`
	PreviousAddresses []string `json:"previous_addresses,omitempty"`
}

type BrokerEvidence struct {
	BrokerID       string `json:"broker_id"`
	BrokerName     string `json:"broker_name"`
	BrokerEmail    string `json:"broker_email,omitempty"`
	BrokerWebsite  string `json:"broker_website,omitempty"`
	PipelineStatus string `json:"pipeline_status,omitempty"`
	PipelineSetBy  string `json:"pipeline_set_by,omitempty"`
	// PastDeadline and DeadlineDate describe the removal request. A broker that
	// has only been sent a check has neither; see CheckDeadlineDate.
	PastDeadline bool       `json:"past_deadline"`
	DeadlineDate *time.Time `json:"deadline_date,omitempty"`
	// CheckDeadlineDate is when a reply to the check was asked for, and
	// CheckPastDeadline whether that has passed with no substantive reply.
	CheckPastDeadline bool               `json:"check_past_deadline,omitempty"`
	CheckDeadlineDate *time.Time         `json:"check_deadline_date,omitempty"`
	Requests          []RequestEvidence  `json:"requests"`
	Responses         []ResponseEvidence `json:"responses"`
}

type RequestEvidence struct {
	SentAt    time.Time `json:"sent_at"`
	Recipient string    `json:"recipient"`
	Template  string    `json:"template"`
	// Stage is "remove" (a removal request) or "check" (a request to confirm
	// whether the broker holds anything).
	Stage           string `json:"stage"`
	LegalBasis      string `json:"legal_basis"`
	MessageID       string `json:"message_id,omitempty"`
	Status          string `json:"status"`
	Manual          bool   `json:"sent_manually"`
	Error           string `json:"error,omitempty"`
	RenderedSubject string `json:"reconstructed_subject,omitempty"`
	RenderedBody    string `json:"reconstructed_body,omitempty"`
	// SiteSearch marks a search of the broker's public site that you did and
	// recorded yourself: nothing was sent. SearchResult is found, not_found or
	// blocked, and ListingURL the page that listed you (found only).
	SiteSearch bool `json:"site_search,omitempty"`
	// Minimal marks a removal request sent with your name and email only
	// (options.unverifiable_brokers: minimal); Reminder a check that was the
	// reminder of an unanswered one.
	Minimal      bool   `json:"minimal_profile,omitempty"`
	Reminder     bool   `json:"check_reminder,omitempty"`
	SearchResult string `json:"search_result,omitempty"`
	ListingURL   string `json:"listing_url,omitempty"`
}

type ResponseEvidence struct {
	ReceivedAt  time.Time `json:"received_at"`
	Type        string    `json:"type"`
	From        string    `json:"from,omitempty"`
	Subject     string    `json:"subject,omitempty"`
	Confidence  float64   `json:"confidence"`
	Body        string    `json:"body,omitempty"`
	FormURL     string    `json:"form_url,omitempty"`
	ConfirmURL  string    `json:"confirm_url,omitempty"`
	NeedsReview bool      `json:"needs_review"`
}

type EvidenceSummary struct {
	TotalRequests    int      `json:"total_requests"`
	Sent             int      `json:"sent"`
	Failed           int      `json:"failed"`
	BrokersContacted int      `json:"brokers_contacted"`
	BrokersResponded int      `json:"brokers_responded"`
	PastDeadline     []string `json:"past_deadline_no_reply"`
	// CheckPastDeadline lists brokers whose check went unanswered past its due date.
	CheckPastDeadline []string `json:"check_past_deadline_no_reply,omitempty"`
}

// legalBasisFor returns the citation and statutory deadline for a template name.
func legalBasisFor(templateName string) string {
	switch templateName {
	case "gdpr":
		return "GDPR Article 17 (Right to Erasure). The controller must respond within one month (Article 12(3))."
	case "ccpa":
		return "CCPA / California Civil Code § 1798.105 (Right to Delete). The business must respond within 45 days (§ 1798.130)."
	default:
		return "Multiple privacy laws (GDPR, CCPA/CPRA, VCDPA, CPA). A response within 30 days was requested."
	}
}

// lawFor resolves which law a request cites. The built-in templates name their
// own ("gdpr", "ccpa"); "custom" uses options.custom_template_law, which is ""
// when the config doesn't say.
func lawFor(templateName, customLaw string) string {
	switch templateName {
	case emailtmpl.CustomName:
		return strings.ToLower(strings.TrimSpace(customLaw))
	case emailtmpl.CheckPOPIA:
		return "popia"
	case emailtmpl.CheckGDPR:
		return "gdpr"
	case emailtmpl.CheckGeneric:
		return ""
	}
	return templateName
}

// legalBasisForRequest is legalBasisFor for a request in a given step. Only
// requests that say which law they invoke get a specific citation; anything
// else keeps the generic wording.
func legalBasisForRequest(stage history.Stage, templateName, customLaw string) string {
	law := lawFor(templateName, customLaw)
	switch {
	case stage == history.StageCheck && law == "popia":
		return "POPIA section 23(1)(a) (confirmation, free of charge, of whether the responsible party holds personal information). The section sets no time limit; a reply within 30 days was requested."
	case stage == history.StageCheck && law == "gdpr":
		return "GDPR Article 15 (right of access, including confirmation that personal data is processed). The controller must respond within one month (Article 12(3))."
	case stage == history.StageCheck:
		return "Request to confirm whether the broker holds personal information about the data subject. A reply within 30 days was requested."
	case law == "popia":
		return "POPIA section 24 (correction or deletion) and section 11(3) (objection), with Regulations 2 and 3 as amended in April 2025. The responsible party must tell the data subject in writing what it did within 30 days (Regulation 3.6)."
	}
	return legalBasisFor(law)
}

// substantiveResponse reports whether a response type counts as the controller
// actually engaging with the request (vs. silence, a bounce, or noise).
func substantiveResponse(responseType string) bool {
	switch responseType {
	case "success", "rejected", "form_required", "confirmation_required", "no_data_held",
		"holds_data", "identity_required": // answers to a check
		return true
	default:
		return false
	}
}

// deadlineFor returns the statutory response deadline for a request.
func deadlineFor(templateName string, sentAt time.Time) time.Time {
	switch templateName {
	case "ccpa":
		return sentAt.AddDate(0, 0, 45)
	case "gdpr":
		return sentAt.AddDate(0, 1, 0)
	default:
		return sentAt.AddDate(0, 0, 30)
	}
}

// Build assembles the evidence report for one profile from its history.
func Build(
	profile config.Profile,
	requests []history.Record,
	responses []history.BrokerResponse,
	brokerDB *broker.BrokerDatabase,
	engine *emailtmpl.Engine,
	since time.Time,
	now time.Time,
) EvidenceReport {
	report := EvidenceReport{
		GeneratedAt: now,
		Authority:   dpa.ForCountry(profile.Country),
		Subject: DataSubject{
			FullName:          profile.FullName(),
			Email:             profile.Email,
			DateOfBirth:       profile.DateOfBirth,
			Phone:             profile.Phone,
			Address:           joinAddress(profile),
			NameVariants:      profile.NameVariants,
			AdditionalEmails:  profile.AdditionalEmails,
			AdditionalPhones:  profile.AdditionalPhones,
			PreviousAddresses: profile.PreviousAddresses,
		},
	}

	responsesByBroker := map[string][]history.BrokerResponse{}
	for _, r := range responses {
		responsesByBroker[r.BrokerID] = append(responsesByBroker[r.BrokerID], r)
	}

	// Group requests by broker, preserving first-seen order.
	var order []string
	byBroker := map[string][]history.Record{}
	for _, req := range requests {
		if !since.IsZero() && req.SentAt.Before(since) {
			continue
		}
		if _, seen := byBroker[req.BrokerID]; !seen {
			order = append(order, req.BrokerID)
		}
		byBroker[req.BrokerID] = append(byBroker[req.BrokerID], req)
	}

	customLaw := engine.CustomLaw()
	pastDeadlineSet := map[string]bool{}
	for _, brokerID := range order {
		reqs := byBroker[brokerID]
		// empty slices, not nil: JSON consumers get [] rather than null
		be := BrokerEvidence{BrokerID: brokerID, Requests: []RequestEvidence{}, Responses: []ResponseEvidence{}}
		b := brokerDB.FindByID(brokerID)
		if b != nil {
			be.BrokerName = b.Name
			be.BrokerEmail = b.Email
			be.BrokerWebsite = b.Website
		}
		if be.BrokerName == "" && len(reqs) > 0 {
			be.BrokerName = reqs[0].BrokerName
		}

		// Each step is judged on its own: the removal deadline runs from the first
		// removal request, the check's from the first check. A broker with no
		// check rows is judged exactly as before.
		var latestPipeline history.PipelineStatus
		var latestActor string
		var earliestRemove, earliestCheck time.Time
		var anyRemove, anyCheck, hasCheckRows bool
		var removeTemplate, checkTemplate string
		var prev *history.Record // the last request that went out, for spotting a reminder
		for i := range reqs {
			req := reqs[i]
			stage := req.Stage
			if stage == "" {
				stage = history.StageRemove
			}
			// A check sent while the previous one was still unanswered is the
			// reminder of it, and is rebuilt as one.
			var reminderOf time.Time
			if stage == history.StageCheck && req.SentMethod != history.SentMethodSearch && prev != nil &&
				prev.Stage == history.StageCheck && prev.SentMethod != history.SentMethodSearch &&
				(prev.PipelineStatus == "" || prev.PipelineStatus == history.PipelineCheckSent) {
				reminderOf = prev.SentAt
			}
			if req.Status != history.StatusFailed {
				prev = &reqs[i]
			}
			re := RequestEvidence{
				SentAt:     req.SentAt,
				Recipient:  req.Email,
				Template:   req.Template,
				Stage:      string(stage),
				LegalBasis: legalBasisForRequest(stage, req.Template, customLaw),
				MessageID:  req.MessageID,
				Status:     string(req.Status),
				Manual:     req.SentMethod == "manual",
				Error:      req.Error,
				Minimal:    req.MinimalProfile,
				Reminder:   !reminderOf.IsZero(),
			}
			if b != nil {
				var mail *emailtmpl.Email
				var err error
				switch {
				case !reminderOf.IsZero():
					mail, err = engine.RenderCheckReminder(req.Template, profile, *b, reminderOf)
				case stage == history.StageCheck:
					mail, err = engine.RenderCheck(req.Template, profile, *b) // a check went out with the minimal profile
				case req.MinimalProfile:
					mail, err = engine.RenderMinimal(req.Template, profile, *b)
				default:
					mail, err = engine.Render(req.Template, profile, *b)
				}
				if err == nil {
					re.RenderedSubject = mail.Subject
					re.RenderedBody = mail.Body
				}
			}
			if result, ok := history.SearchResultFor(req); ok {
				// A search you did yourself: no letter, no recipient, no reply due.
				re.Recipient, re.LegalBasis, re.RenderedSubject, re.RenderedBody = "", "", "", ""
				re.SiteSearch, re.SearchResult, re.ListingURL = true, string(result), req.ListingURL
				be.Requests = append(be.Requests, re)
				if req.PipelineStatus != "" {
					latestPipeline, latestActor = req.PipelineStatus, req.PipelineActor
				}
				continue
			}
			be.Requests = append(be.Requests, re)
			if req.PipelineStatus != "" {
				latestPipeline, latestActor = req.PipelineStatus, req.PipelineActor
			}
			if stage == history.StageCheck {
				hasCheckRows = true
				if checkTemplate == "" {
					checkTemplate = req.Template
				}
			} else if removeTemplate == "" {
				removeTemplate = req.Template
			}
			if req.Status == history.StatusSent && !req.SentAt.IsZero() {
				if stage == history.StageCheck {
					if !anyCheck || req.SentAt.Before(earliestCheck) {
						earliestCheck, anyCheck = req.SentAt, true
					}
				} else if !anyRemove || req.SentAt.Before(earliestRemove) {
					earliestRemove, anyRemove = req.SentAt, true
				}
			}
		}
		be.PipelineStatus = string(latestPipeline)
		be.PipelineSetBy = latestActor

		resp := responsesByBroker[brokerID]
		sort.SliceStable(resp, func(i, j int) bool { return resp[i].ReceivedAt.Before(resp[j].ReceivedAt) })
		// A reply answers the newest request sent before it arrived. With only
		// one step that is every reply; with two, a reply that came in before
		// the removal request went out belongs to the check.
		removeAnswered, checkAnswered := false, false
		for _, r := range resp {
			be.Responses = append(be.Responses, ResponseEvidence{
				ReceivedAt:  r.ReceivedAt,
				Type:        r.ResponseType,
				From:        r.EmailFrom,
				Subject:     r.EmailSubject,
				Confidence:  r.Confidence,
				Body:        r.EmailBody,
				FormURL:     r.FormURL,
				ConfirmURL:  r.ConfirmURL,
				NeedsReview: r.NeedsReview,
			})
			if !(substantiveResponse(r.ResponseType) && (r.ResponseType != "no_data_held" || (!r.NeedsReview && r.Confidence >= 0.7))) {
				continue
			}
			switch {
			case !hasCheckRows:
				removeAnswered = true
			case anyRemove && !r.ReceivedAt.Before(earliestRemove):
				removeAnswered = true
			case anyCheck && !r.ReceivedAt.Before(earliestCheck) && (!anyRemove || r.ReceivedAt.Before(earliestRemove)):
				checkAnswered = true
			}
		}

		if anyRemove {
			deadline := deadlineFor(lawFor(removeTemplate, customLaw), earliestRemove)
			be.DeadlineDate = &deadline
			if !removeAnswered && now.After(deadline) {
				be.PastDeadline = true
				if !pastDeadlineSet[be.BrokerName] {
					pastDeadlineSet[be.BrokerName] = true
					report.Summary.PastDeadline = append(report.Summary.PastDeadline, be.BrokerName)
				}
			}
		}
		if anyCheck {
			deadline := deadlineFor(lawFor(checkTemplate, customLaw), earliestCheck)
			be.CheckDeadlineDate = &deadline
			if !checkAnswered && now.After(deadline) {
				be.CheckPastDeadline = true
				report.Summary.CheckPastDeadline = append(report.Summary.CheckPastDeadline, be.BrokerName)
			}
		}

		report.Brokers = append(report.Brokers, be)
	}

	// A recorded site search contacts nobody, so it isn't a request here, and
	// a broker you have only searched for isn't counted as contacted.
	contacted := map[string]bool{}
	for _, req := range requests {
		if !since.IsZero() && req.SentAt.Before(since) {
			continue
		}
		if req.SentMethod == history.SentMethodSearch {
			continue
		}
		contacted[req.BrokerID] = true
		report.Summary.TotalRequests++
		switch req.Status {
		case history.StatusSent:
			report.Summary.Sent++
		case history.StatusFailed:
			report.Summary.Failed++
		}
	}
	report.Summary.BrokersContacted = len(contacted)
	for _, be := range report.Brokers {
		if len(be.Responses) > 0 {
			report.Summary.BrokersResponded++
		}
	}
	return report
}

func joinAddress(p config.Profile) string {
	parts := []string{}
	for _, s := range []string{p.Address, p.City, p.State, p.ZipCode, country.Display(p.Country)} {
		if strings.TrimSpace(s) != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ", ")
}

// RenderHTML renders the printable report.
func RenderHTML(report EvidenceReport) ([]byte, error) {
	t, err := template.New("evidence").Funcs(template.FuncMap{
		"date":     func(t time.Time) string { return t.Format("2 January 2006") },
		"datetime": func(t time.Time) string { return t.Format("2 January 2006, 15:04 MST") },
		"pct":      func(f float64) string { return fmt.Sprintf("%.0f%%", f*100) },
		"nonzero":  func(t time.Time) bool { return !t.IsZero() },
	}).Parse(evidenceHTMLTemplate)
	if err != nil {
		return nil, err
	}
	var buf strings.Builder
	if err := t.Execute(&buf, report); err != nil {
		return nil, err
	}
	return []byte(buf.String()), nil
}

const evidenceHTMLTemplate = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Data removal evidence report - {{.Subject.FullName}}</title>
<style>
  body { font: 15px/1.55 -apple-system, "Segoe UI", Roboto, sans-serif; color: #1a1a1a; max-width: 820px; margin: 2rem auto; padding: 0 1rem; }
  h1 { font-size: 1.5rem; margin-bottom: .25rem; }
  h2 { font-size: 1.15rem; margin-top: 2.5rem; border-bottom: 2px solid #ddd; padding-bottom: .3rem; }
  h3 { font-size: 1rem; margin: 1.5rem 0 .4rem; }
  .muted { color: #666; }
  .meta { color: #666; font-size: .9rem; margin-bottom: 2rem; }
  dl { display: grid; grid-template-columns: max-content 1fr; gap: .2rem 1rem; margin: .5rem 0; }
  dt { font-weight: 600; }
  .broker { border: 1px solid #e0e0e0; border-radius: 6px; padding: 1rem 1.25rem; margin: 1rem 0; }
  .broker.past-deadline { border-color: #c0392b; background: #fdf3f2; }
  .flag { display: inline-block; background: #c0392b; color: #fff; font-size: .75rem; padding: .1rem .5rem; border-radius: 3px; vertical-align: middle; }
  .event { border-left: 3px solid #ccc; padding: .3rem 0 .3rem .8rem; margin: .5rem 0; }
  .event.sent { border-color: #2980b9; }
  .event.failed { border-color: #c0392b; }
  .event.response { border-color: #27ae60; }
  pre { white-space: pre-wrap; background: #f7f7f7; border: 1px solid #eee; padding: .75rem; border-radius: 4px; font-size: .85rem; overflow-x: auto; }
  details { margin: .4rem 0; }
  summary { cursor: pointer; color: #2980b9; }
  table.summary { border-collapse: collapse; margin: 1rem 0; }
  table.summary td { padding: .2rem 1rem .2rem 0; }
  .disclaimer { font-size: .85rem; color: #666; font-style: italic; }
  @media print { .broker { break-inside: avoid; } }
</style>
</head>
<body>
<h1>Data removal request - evidence report</h1>
<p class="meta">Generated {{datetime .GeneratedAt}}{{if .ProfileID}} &middot; profile <code>{{.ProfileID}}</code>{{end}}</p>

<h2>Data subject</h2>
<dl>
  <dt>Name</dt><dd>{{.Subject.FullName}}{{range .Subject.NameVariants}} &middot; also {{.}}{{end}}</dd>
  <dt>Email</dt><dd>{{.Subject.Email}}{{range .Subject.AdditionalEmails}} &middot; {{.}}{{end}}</dd>
  {{if .Subject.Address}}<dt>Address</dt><dd>{{.Subject.Address}}</dd>{{end}}
  {{range .Subject.PreviousAddresses}}<dt>Former address</dt><dd>{{.}}</dd>{{end}}
  {{if .Subject.DateOfBirth}}<dt>Date of birth</dt><dd>{{.Subject.DateOfBirth}}</dd>{{end}}
  {{if .Subject.Phone}}<dt>Phone</dt><dd>{{.Subject.Phone}}{{range .Subject.AdditionalPhones}} &middot; {{.}}{{end}}</dd>{{end}}
</dl>

<h2>Summary</h2>
<table class="summary">
  <tr><td>Requests sent</td><td><strong>{{.Summary.Sent}}</strong> (of {{.Summary.TotalRequests}}; {{.Summary.Failed}} failed to send)</td></tr>
  <tr><td>Brokers contacted</td><td><strong>{{.Summary.BrokersContacted}}</strong></td></tr>
  <tr><td>Brokers that replied</td><td><strong>{{.Summary.BrokersResponded}}</strong></td></tr>
  <tr><td>Past deadline, no substantive reply</td><td><strong>{{len .Summary.PastDeadline}}</strong></td></tr>
  {{if .Summary.CheckPastDeadline}}<tr><td>Check unanswered past its due date</td><td><strong>{{len .Summary.CheckPastDeadline}}</strong></td></tr>{{end}}
</table>
{{if .Summary.PastDeadline}}
<p>The following controllers have not substantively responded within the statutory
period and are candidates for a complaint to a supervisory authority
{{if .Authority}}(for {{.Authority.Country}}: <strong>{{.Authority.Authority}}</strong>{{if .Authority.Acronym}} ({{.Authority.Acronym}}){{end}}{{with .Authority.Law}}, under {{.}}{{end}} &ndash; <a href="{{.Authority.Website}}">{{.Authority.Website}}</a>){{end}}:</p>
<ul>{{range .Summary.PastDeadline}}<li>{{.}}</li>{{end}}</ul>
{{if and .Authority .Authority.Notes}}<p class="disclaimer">{{.Authority.Notes}}</p>{{end}}
{{end}}

<h2>Per broker</h2>
{{range .Brokers}}
<div class="broker{{if .PastDeadline}} past-deadline{{end}}">
  <h3>{{.BrokerName}} {{if .PastDeadline}}<span class="flag">PAST DEADLINE</span>{{end}}</h3>
  <dl>
    {{if .BrokerEmail}}<dt>Contact</dt><dd>{{.BrokerEmail}}</dd>{{end}}
    {{if .BrokerWebsite}}<dt>Website</dt><dd>{{.BrokerWebsite}}</dd>{{end}}
    {{if .PipelineStatus}}<dt>Current stage</dt><dd>{{.PipelineStatus}}</dd>{{end}}
    {{if and .DeadlineDate (nonzero .DeadlineDate)}}<dt>Response deadline</dt><dd>{{date .DeadlineDate}}</dd>{{end}}
    {{if and .CheckDeadlineDate (nonzero .CheckDeadlineDate)}}<dt>Check reply due</dt><dd>{{date .CheckDeadlineDate}}{{if .CheckPastDeadline}} (no substantive reply){{end}}</dd>{{end}}
  </dl>

  {{range .Requests}}
  {{if .SiteSearch}}
  <div class="event">
    <strong>Searched the broker's public site</strong> {{if nonzero .SentAt}}on {{datetime .SentAt}}{{end}}, recorded by hand:
    {{if eq .SearchResult "found"}}found a listing{{else if eq .SearchResult "not_found"}}no listing found{{else}}the search was blocked{{end}}.
    No request was sent.<br>
    {{if .ListingURL}}<span class="muted">Listing:</span> <code>{{.ListingURL}}</code><br>{{end}}
  </div>
  {{else}}
  <div class="event {{.Status}}">
    <strong>{{if .Reminder}}Check reminder sent{{else if eq .Stage "check"}}Check request sent{{else}}Request sent{{end}}{{if .Manual}} by hand{{end}}{{if .Minimal}} (name and email only){{end}}</strong> {{if nonzero .SentAt}}on {{datetime .SentAt}}{{end}} to {{.Recipient}}
    ({{.Status}}{{if .Manual}}, recorded manually{{end}}{{if .Error}}: {{.Error}}{{end}})<br>
    <span class="muted">Legal basis:</span> {{.LegalBasis}}<br>
    {{if .MessageID}}<span class="muted">Message-ID:</span> <code>{{.MessageID}}</code><br>{{end}}
    {{if .RenderedBody}}
    <details>
      <summary>Reconstructed email</summary>
      <p class="disclaimer">Reconstructed from the "{{.Template}}" template on record with the
      current profile details. The exact message transmitted at the time is not archived.</p>
      <p><strong>Subject:</strong> {{.RenderedSubject}}</p>
      <pre>{{.RenderedBody}}</pre>
    </details>
    {{end}}
  </div>
  {{end}}
  {{end}}

  {{if .Responses}}
    {{range .Responses}}
    <div class="event response">
      <strong>Reply received</strong> {{if nonzero .ReceivedAt}}on {{datetime .ReceivedAt}}{{end}} -
      classified <strong>{{.Type}}</strong>{{if .NeedsReview}} <span class="muted">(low confidence {{pct .Confidence}}, manual review advised)</span>{{end}}<br>
      {{if .From}}<span class="muted">From:</span> {{.From}}<br>{{end}}
      {{if .Subject}}<span class="muted">Subject:</span> {{.Subject}}<br>{{end}}
      {{if .FormURL}}<span class="muted">Opt-out form:</span> {{.FormURL}}<br>{{end}}
      {{if .ConfirmURL}}<span class="muted">Confirmation link:</span> {{.ConfirmURL}}<br>{{end}}
      {{if .Body}}<details><summary>Reply text</summary><pre>{{.Body}}</pre></details>{{end}}
    </div>
    {{end}}
  {{else}}
    <div class="event"><em>No reply recorded.</em></div>
  {{end}}
</div>
{{end}}

<h2>Notes</h2>
<p class="disclaimer">This report is generated from Delistd's local history database
(<code>~/.eraser/history.db</code>). "Reply received" entries are Delistd's automatic
classification of inbound email and may not capture every message. Reconstructed
emails are regenerated from the request template, not retrieved from a sent-mail
archive. You are responsible for what you submit to any authority, and this report
is not legal advice.</p>
</body>
</html>
`
