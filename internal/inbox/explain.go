package inbox

import (
	"regexp"
	"sort"
	"strings"
)

// Span is a byte range [Start, End) in the text it was found in.
type Span struct{ Start, End int }

// Explanation is what in a reply points to the way it was read: the phrases
// that matched the patterns for its type, and where they sit in the subject
// and the body, so the web UI can highlight them.
type Explanation struct {
	Phrases []string // distinct matched phrases, subject first, at most maxPhrases
	Subject []Span
	Body    []Span
}

const maxPhrases = 4

// explainPatterns are the body and subject patterns behind each verdict. A
// type with none (unknown, bounced) has nothing to show.
func explainPatterns(t ResponseType) (body, subject []*regexp.Regexp) {
	switch t {
	case ResponseSuccess:
		return successPatterns, subjectSuccessPatterns
	case ResponseNoData:
		return noDataPatterns, subjectNoDataPatterns
	case ResponseFormRequired:
		return formRequiredPatterns, subjectFormPatterns
	case ResponseConfirmationRequired:
		return confirmationPatterns, nil
	case ResponseRejected:
		return rejectionPatterns, subjectRejectionPatterns
	case ResponsePending:
		return pendingPatterns, subjectPendingPatterns
	case ResponseHoldsData:
		return holdsDataPatterns, holdsDataPatterns
	case ResponseIdentityRequired:
		return identityPatterns, nil
	}
	return nil, nil
}

// Explain finds the phrases in a stored reply that match the patterns for the
// type it was given. It runs the classifier's own patterns again, so it shows
// the wording that counted, not a guess. Quoted text (our own letter) is not
// skipped here: the spans must line up with the body as shown.
func Explain(subject, body string, t ResponseType) Explanation {
	bodyPats, subjectPats := explainPatterns(t)
	var ex Explanation
	seen := map[string]bool{}
	add := func(text string, spans []Span) {
		for _, sp := range spans {
			if len(ex.Phrases) >= maxPhrases {
				return
			}
			p := tidyPhrase(text[sp.Start:sp.End])
			if p == "" || seen[strings.ToLower(p)] {
				continue
			}
			seen[strings.ToLower(p)] = true
			ex.Phrases = append(ex.Phrases, p)
		}
	}
	ex.Subject = findSpans(subjectPats, subject)
	add(subject, ex.Subject)
	ex.Body = findSpans(bodyPats, body)
	add(body, ex.Body)
	return ex
}

// findSpans returns every match of the patterns in text, sorted, with
// overlapping matches merged so each can be wrapped in one highlight.
func findSpans(patterns []*regexp.Regexp, text string) []Span {
	if text == "" {
		return nil
	}
	var spans []Span
	for _, p := range patterns {
		for _, m := range p.FindAllStringIndex(text, 5) {
			if m[1] > m[0] {
				spans = append(spans, Span{m[0], m[1]})
			}
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	var out []Span
	for _, sp := range spans {
		if n := len(out); n > 0 && sp.Start <= out[n-1].End {
			if sp.End > out[n-1].End {
				out[n-1].End = sp.End
			}
			continue
		}
		out = append(out, sp)
	}
	return out
}

// tidyPhrase collapses whitespace and trims punctuation for display.
func tidyPhrase(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Trim(s, " .,;:")
	if r := []rune(s); len(r) > 120 {
		s = string(r[:117]) + "…"
	}
	return s
}
