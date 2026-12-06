package evidence

import (
	"fmt"
	"html/template"
	"sort"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/dpa"
)

// A complaint pack turns a broker that let its reply deadline pass into a
// ready-to-submit complaint: the complaint form's fields filled in from the
// profile (an identity number is left for the person to add), a factual
// draft of the reasons, and the letters and replies as the evidence to
// attach. Nothing is sent: the person submits it to the authority.
//
// For South Africa the fields follow the Information Regulator's Form 5
// (POPIA Regulation 7, section 74 complaint), and the instructions point to
// its eService Portal. Sources, read 2026-12-06:
// https://inforegulator.org.za/complaints/, https://inforegulator.org.za/popia-forms/
// and its Rules of Procedure for handling complaints (October 2021).

const (
	zaPortal = "https://eservices.inforegulator.org.za/complaints/default.aspx"
	zaForm5  = "https://inforegulator.org.za/wp-content/uploads/2020/07/FORM-5-COMPLAINT-REGARDING-INTERFERENCE-WITH-THE-PROTECTION-OF-AN-ADJUDICATOR.pdf"
)

// Complaint is one broker's complaint pack.
type Complaint struct {
	GeneratedAt time.Time
	Surname     string
	FullNames   string
	Subject     DataSubject
	Broker      BrokerEvidence
	Authority   *dpa.Authority
	SouthAfrica bool
	Portal      string
	Form5       string
	// Step is "removal" or "check": the request whose deadline passed.
	Step      string
	FirstSent time.Time
	Deadline  time.Time
	Reasons   string
	Letters   []RequestEvidence
	Replies   []ResponseEvidence
}

// ComplaintCandidates are the brokers whose reply deadline passed without a
// substantive answer, removal requests first.
func ComplaintCandidates(report EvidenceReport) []BrokerEvidence {
	var out []BrokerEvidence
	for _, b := range report.Brokers {
		if b.PastDeadline || b.CheckPastDeadline {
			out = append(out, b)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].BrokerName < out[j].BrokerName })
	return out
}

// BuildComplaint prepares the complaint pack for brokerID, which must be a
// complaint candidate in report.
func BuildComplaint(profile config.Profile, report EvidenceReport, brokerID string, now time.Time) (*Complaint, error) {
	var be *BrokerEvidence
	for i := range report.Brokers {
		if report.Brokers[i].BrokerID == brokerID {
			be = &report.Brokers[i]
		}
	}
	if be == nil {
		return nil, fmt.Errorf("no requests to %q in this profile's history", brokerID)
	}
	if !be.PastDeadline && !be.CheckPastDeadline {
		return nil, fmt.Errorf("%s is not past its reply deadline without an answer, so there is nothing to complain about yet", be.BrokerName)
	}
	c := &Complaint{
		GeneratedAt: now,
		Surname:     profile.LastName,
		FullNames:   strings.TrimSpace(profile.FirstName + " " + profile.MiddleName),
		Subject:     report.Subject,
		Broker:      *be,
		Authority:   report.Authority,
		SouthAfrica: report.Authority != nil && report.Authority.Code == "ZA",
		Portal:      zaPortal,
		Form5:       zaForm5,
		Step:        "removal",
	}
	if !be.PastDeadline {
		c.Step = "check"
	}
	stage := "remove"
	if c.Step == "check" {
		stage = "check"
	}
	for _, r := range be.Requests {
		if r.Stage != stage || r.SiteSearch || r.Status != "sent" {
			continue
		}
		if c.FirstSent.IsZero() || r.SentAt.Before(c.FirstSent) {
			c.FirstSent = r.SentAt
		}
		c.Letters = append(c.Letters, r)
	}
	if c.Step == "check" && be.CheckDeadlineDate != nil {
		c.Deadline = *be.CheckDeadlineDate
	} else if be.DeadlineDate != nil {
		c.Deadline = *be.DeadlineDate
	}
	for _, r := range be.Responses {
		if !r.ReceivedAt.Before(c.FirstSent) {
			c.Replies = append(c.Replies, r)
		}
	}
	c.Reasons = c.draftReasons(now)
	return c, nil
}

func (c *Complaint) draftReasons(now time.Time) string {
	day := func(t time.Time) string { return t.Format("2 January 2006") }
	var asked string
	switch {
	case c.Step == "check" && c.SouthAfrica:
		asked = "a request under section 23(1)(a) of POPIA to confirm, free of charge, whether it holds personal information about me"
	case c.SouthAfrica:
		asked = "a request under section 24 of POPIA to delete the personal information it holds about me"
	case c.Step == "check":
		asked = "a request to confirm whether it holds personal information about me"
	default:
		asked = "a request to delete the personal information it holds about me"
	}
	got := "no reply at all"
	if len(c.Replies) > 0 {
		got = "no answer to the request (only " + replyKinds(c.Replies) + ")"
	}
	extra := ""
	if len(c.Letters) > 1 {
		extra = fmt.Sprintf(" I sent it %d times in all, the last on %s.", len(c.Letters), day(c.Letters[len(c.Letters)-1].SentAt))
	}
	return fmt.Sprintf("On %s I sent %s, by email to %s, %s.%s A reply was due by %s. As of %s I have received %s. "+
		"I ask the Regulator to investigate %s's failure to respond to my request, and to require it to answer it.",
		day(c.FirstSent), c.Broker.BrokerName, c.Broker.BrokerEmail, asked, extra, day(c.Deadline), day(now), got, c.Broker.BrokerName)
}

// replyKinds describes the replies that didn't answer: "an automated
// acknowledgement", "2 replies that did not answer it".
func replyKinds(replies []ResponseEvidence) string {
	acks := 0
	for _, r := range replies {
		if r.Type == "pending" {
			acks++
		}
	}
	if acks == len(replies) {
		if acks == 1 {
			return "an automated acknowledgement"
		}
		return fmt.Sprintf("%d automated acknowledgements", acks)
	}
	if len(replies) == 1 {
		return "a reply that did not answer it"
	}
	return fmt.Sprintf("%d replies that did not answer it", len(replies))
}

// RenderComplaintHTML is the printable pack.
func RenderComplaintHTML(c *Complaint) ([]byte, error) {
	t, err := template.New("complaint").Funcs(template.FuncMap{
		"date":     func(t time.Time) string { return t.Format("2 January 2006") },
		"datetime": func(t time.Time) string { return t.Format("2 January 2006, 15:04 MST") },
		"nonzero":  func(t time.Time) bool { return !t.IsZero() },
		"or":       func(a, b string) string { return map[bool]string{true: a, false: b}[a != ""] },
	}).Parse(complaintHTML)
	if err != nil {
		return nil, err
	}
	var buf strings.Builder
	if err := t.Execute(&buf, c); err != nil {
		return nil, err
	}
	return []byte(buf.String()), nil
}

const complaintHTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Complaint about {{.Broker.BrokerName}}</title>
<style>
  body { font: 15px/1.55 -apple-system, "Segoe UI", Roboto, sans-serif; color: #1a1a1a; background: #fff; max-width: 820px; margin: 2rem auto; padding: 0 1rem; }
  h1 { font-size: 1.45rem; margin-bottom: .25rem; }
  h2 { font-size: 1.1rem; margin-top: 2rem; border-bottom: 2px solid #ddd; padding-bottom: .3rem; }
  .muted { color: #555; }
  .box { border: 1px solid #ccc; border-radius: 8px; padding: .8rem 1rem; background: #f7f7f5; }
  table { border-collapse: collapse; width: 100%; }
  th, td { text-align: left; vertical-align: top; padding: .35rem .5rem; border-bottom: 1px solid #e3e3e3; }
  th { width: 34%; font-weight: 600; }
  .fill { color: #8a2b00; font-style: italic; }
  textarea { width: 100%; min-height: 9rem; font: inherit; padding: .5rem; box-sizing: border-box; }
  pre { white-space: pre-wrap; background: #f7f7f5; padding: .75rem; border-radius: 6px; font-size: .85rem; }
  @media print { textarea { border: none; } .noprint { display: none; } }
</style>
</head>
<body>
<h1>Complaint about {{.Broker.BrokerName}}</h1>
<p class="muted">Prepared by Delistd on {{date .GeneratedAt}} for {{.Subject.FullName}}. Nothing has been sent: you submit it yourself. Check every detail before you do; this is not legal advice.</p>

<div class="box">
<strong>How to submit it</strong>
{{if .SouthAfrica}}
<ol>
  <li>Register or log in on the Information Regulator's <a href="{{.Portal}}">eService Portal</a> and lodge a complaint about an organisation's failure to respond to your POPIA request. Or fill in <a href="{{.Form5}}">Form 5</a> (Part I) and send it to the Regulator.</li>
  <li>Copy the details below into the form, adding your identity number.</li>
  <li>Attach this page (Print, then Save as PDF) as the documentary evidence the form asks for, and sign where the form asks you to.</li>
</ol>
<p class="muted">The Regulator's Rules of Procedure say it acknowledges a complaint with a reference number within 14 days, and may not accept one lodged more than three years after the matter arose. Its staff will help you put a complaint in writing, free of charge.</p>
{{else if .Authority}}
<p>Lodge it with {{.Authority.Authority}}{{with .Authority.Acronym}} ({{.}}){{end}}: <a href="{{.Authority.Website}}">{{.Authority.Website}}</a>. Copy the details below into its complaint form and attach this page as evidence.</p>
{{else}}
<p>Lodge it with the data protection authority for your country, copying the details below into its complaint form and attaching this page as evidence.</p>
{{end}}
</div>

<h2>A. Particulars of complainant</h2>
<table>
  <tr><th>Surname</th><td>{{.Surname}}</td></tr>
  <tr><th>Full names</th><td>{{.FullNames}}</td></tr>
  <tr><th>Identity number</th><td class="fill">add it yourself</td></tr>
  <tr><th>Residential, postal or business address</th><td>{{or .Subject.Address "add it yourself"}}</td></tr>
  <tr><th>Contact number(s)</th><td>{{or .Subject.Phone "add it yourself"}}</td></tr>
  <tr><th>E-mail address</th><td>{{.Subject.Email}}</td></tr>
</table>

<h2>B. Particulars of the responsible party</h2>
<table>
  <tr><th>Name of private body</th><td>{{.Broker.BrokerName}}</td></tr>
  <tr><th>E-mail address</th><td>{{or .Broker.BrokerEmail "-"}}</td></tr>
  <tr><th>Website</th><td>{{or .Broker.BrokerWebsite "-"}}</td></tr>
  <tr><th>Postal or business address</th><td class="fill">add it if you know it (its PAIA manual usually gives one)</td></tr>
</table>

<h2>C. Reasons for complaint</h2>
<p class="muted noprint">A factual draft from your history. Edit it here before printing, or copy it into the form.</p>
<textarea aria-label="Reasons for complaint">{{.Reasons}}</textarea>

<h2>Evidence</h2>
<table>
  <tr><th>First request sent</th><td>{{if nonzero .FirstSent}}{{date .FirstSent}}{{end}}</td></tr>
  <tr><th>Reply due by</th><td>{{if nonzero .Deadline}}{{date .Deadline}}{{end}}</td></tr>
  <tr><th>Replies received</th><td>{{if .Replies}}{{len .Replies}}{{else}}none{{end}}</td></tr>
</table>
{{range .Replies}}
<p><strong>Reply received {{datetime .ReceivedAt}}</strong>{{with .From}} from {{.}}{{end}}: {{.Subject}}<span class="muted"> (read as: {{.Type}})</span></p>
{{end}}
{{range .Letters}}
<h2>{{if .Reminder}}Reminder sent{{else}}Letter sent{{end}} {{datetime .SentAt}}</h2>
<p class="muted">To {{.Recipient}}{{if .Manual}}, sent by hand{{end}}{{with .MessageID}}. Message-ID: <code>{{.}}</code>{{end}}</p>
{{if .RenderedBody}}<p><strong>Subject:</strong> {{.RenderedSubject}}</p><pre>{{.RenderedBody}}</pre>
<p class="muted">Rebuilt from the template on record with your current details; the exact message sent is in your mailbox's Sent folder.</p>{{end}}
{{end}}
</body>
</html>`
