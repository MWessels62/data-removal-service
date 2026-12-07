package web

import (
	"html/template"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/inbox"
)

// replyView is a stored reply ready to show: its text with the wording that
// decided how it was read highlighted, and that wording listed as "why".
type replyView struct {
	Subject   template.HTML
	Body      template.HTML
	Why       []string
	WhyNote   string // said instead of phrases when none matched
	Sealed    bool   // stored encrypted for a profile that is logged out
	Truncated bool   // Body was cut to the limit
	// SenderUnverified: the mail provider didn't vouch for the sender, so
	// the reply changed nothing on its own (see inbox.SenderUnverified).
	SenderUnverified bool
}

var htmlBodyPattern = regexp.MustCompile(`(?i)<(html|body|div|p|br|table|span|td)\b`)

// newReplyView builds the view of a reply. limit > 0 cuts the body to about
// that many bytes (the timeline's inline preview); 0 shows all of it.
func newReplyView(resp *history.BrokerResponse, limit int) replyView {
	v := replyView{Sealed: resp.Sealed && resp.EmailBody == "", SenderUnverified: inbox.SenderUnverified(resp.SenderAuth)}
	text := resp.EmailBody
	if htmlBodyPattern.MatchString(text) {
		text = readableText(text)
	}
	text = strings.TrimSpace(text)
	ex := inbox.Explain(resp.EmailSubject, text, inbox.ResponseType(resp.ResponseType))
	v.Subject = markSpans(resp.EmailSubject, ex.Subject, 0)
	if text != "" {
		v.Body = markSpans(text, ex.Body, limit)
		v.Truncated = limit > 0 && len(text) > limit
	}
	v.Why = ex.Phrases
	if len(v.Why) == 0 && !v.Sealed {
		switch inbox.ResponseType(resp.ResponseType) {
		case inbox.ResponseFormRequired:
			if resp.FormURL != "" {
				v.WhyNote = "It links to a web form, which is how this broker takes requests."
			}
		case inbox.ResponseConfirmationRequired:
			if resp.ConfirmURL != "" {
				v.WhyNote = "It contains a link to confirm your request."
			}
		case inbox.ResponseBounced:
			v.WhyNote = "It is a delivery failure notice from a mail server."
		case inbox.ResponseUnknown:
			v.WhyNote = "Nothing in it matched a reply we know, so a person needs to read it."
		}
		if v.WhyNote == "" && resp.EmailBody != "" {
			v.WhyNote = "No single phrase decided it: it was read from the reply as a whole, or set by hand."
		}
	}
	return v
}

// markSpans escapes text and wraps each span in <mark>. With limit > 0 the
// text is cut at a rune boundary near limit and spans past it are dropped.
func markSpans(text string, spans []inbox.Span, limit int) template.HTML {
	if limit > 0 && len(text) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "…"
		limit = cut
	}
	var b strings.Builder
	at := 0
	for _, sp := range spans {
		if limit > 0 && sp.Start >= limit {
			break
		}
		end := sp.End
		if limit > 0 && end > limit {
			end = limit
		}
		if sp.Start < at || end > len(text) {
			continue
		}
		b.WriteString(template.HTMLEscapeString(text[at:sp.Start]))
		b.WriteString(`<mark class="why-mark">`)
		b.WriteString(template.HTMLEscapeString(text[sp.Start:end]))
		b.WriteString(`</mark>`)
		at = end
	}
	b.WriteString(template.HTMLEscapeString(text[at:]))
	return template.HTML(b.String()) // #nosec G203 -- every piece of text above is escaped
}

// blockTags end a paragraph or line when a reply's HTML is shown as text.
var blockTags = map[string]string{
	"p": "\n\n", "div": "\n", "br": "\n", "li": "\n", "tr": "\n", "table": "\n\n",
	"h1": "\n\n", "h2": "\n\n", "h3": "\n\n", "h4": "\n\n", "blockquote": "\n\n", "hr": "\n\n",
}

var (
	spaceRun = regexp.MustCompile(`[ \t\r\f\v]+`)
	blankRun = regexp.MustCompile(`\n[ \t]*\n(\s*\n)+`)
)

// readableText turns an HTML reply into text for reading: paragraphs and line
// breaks kept, tags, images (tracking pixels included), scripts and styles
// dropped. inbox.PlainText flattens to one line, which suits matching, not
// reading.
func readableText(body string) string {
	z := html.NewTokenizer(strings.NewReader(body))
	var b strings.Builder
	skip := 0
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		switch tt {
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			tag := string(name)
			switch tag {
			case "script", "style", "head", "title":
				if tt == html.StartTagToken {
					skip++
				} else if tt == html.EndTagToken && skip > 0 {
					skip--
				}
				continue
			}
			if br, ok := blockTags[tag]; ok && (tt != html.StartTagToken || tag == "br" || tag == "hr") {
				b.WriteString(br)
			} else {
				b.WriteByte(' ')
			}
		case html.TextToken:
			if skip == 0 {
				b.WriteString(html.UnescapeString(strings.ReplaceAll(string(z.Text()), "\n", " ")))
			}
		}
	}
	lines := strings.Split(b.String(), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(spaceRun.ReplaceAllString(l, " "))
	}
	out := strings.Join(lines, "\n")
	out = blankRun.ReplaceAllString(out, "\n\n")
	return strings.TrimSpace(out)
}

// replyLink is a link from a reply, with where it really goes.
type replyLink struct {
	Label, URL, Host string
	Offsite          bool // not on the broker's own site (nor its sender's domain)
}

// replyLinks lists a reply's form and confirmation links, each checked
// against the broker's own domains: its website, reply_domains, and the
// domain the reply came from unless that is a shared mail provider.
func replyLinks(resp *history.BrokerResponse, b *broker.Broker) []replyLink {
	var domains []string
	if _, d, ok := strings.Cut(resp.EmailFrom, "@"); ok {
		domains = append(domains, strings.Trim(d, "> "))
	}
	if b != nil {
		domains = append(domains, b.Domain())
		domains = append(domains, b.ReplyDomains...)
	}
	var out []replyLink
	add := func(label, u string) {
		if u == "" {
			return
		}
		host := inbox.LinkHost(u)
		if host == "" {
			return // not an http(s) link: not offered as a button
		}
		out = append(out, replyLink{Label: label, URL: u, Host: host, Offsite: !inbox.LinkOnDomain(u, domains...)})
	}
	add("Open Form", resp.FormURL)
	add("Open Confirmation Link", resp.ConfirmURL)
	return out
}
