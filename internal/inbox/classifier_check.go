package inbox

import (
	"regexp"
	"strings"

	"github.com/drumandbytes/delistd/internal/history"
)

// Replies to a check (the letter that only asks whether a broker holds
// anything) can say two things a reply to a removal request rarely does.
const (
	ResponseHoldsData        ResponseType = "holds_data"        // the broker says it holds information about you
	ResponseIdentityRequired ResponseType = "identity_required" // the broker wants proof of identity before it answers
)

// holdsDataPatterns need the broker's own first-person wording. Negations
// ("we do not hold") never get here: the no-data verdict runs first.
// These were written before any real replies were collected, so they are
// deliberately narrow; widen them from real replies, not guesses.
var holdsDataPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bwe\s+(can\s+)?confirm\s+that\s+we\s+(do\s+)?(hold|have|process|store)\s+(some\s+)?(of\s+your\s+|your\s+)?(personal\s+)?(information|data|records?|details)`),
	regexp.MustCompile(`(?i)\bwe\s+(do\s+)?(hold|have|process|store)\s+(the\s+following\s+|some\s+)?(personal\s+)?(information|data|records?|details)\s+(about|on|for|relating\s+to|concerning)\s+you`),
	regexp.MustCompile(`(?i)\bwe\s+(have\s+)?(found|located|identified)\s+(a\s+|the\s+following\s+|some\s+)?(records?|information|data|matches|profile|entries)\s+(about|for|on|matching|relating\s+to)\s+you`),
	regexp.MustCompile(`(?i)\bour\s+(records|database|systems?)\s+(show|shows|indicate|indicates|contain|contains)\s+(that\s+we\s+hold\s+)?(the\s+following\s+)?(personal\s+)?(information|data|details|records?)`),
	regexp.MustCompile(`(?i)\byour\s+(personal\s+)?(information|data|details)\s+(is|are)\s+(held|stored|processed)\s+(by\s+us|on\s+our|in\s+our)`),
}

// identityPatterns: the broker wants proof of who you are before it answers.
var identityPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(certified\s+)?cop(y|ies)\s+of\s+your\s+(id|identity\s+(document|card|number)|passport|driver'?s?\s+licen[cs]e)`),
	regexp.MustCompile(`(?i)\bproof\s+of\s+(your\s+)?(identity|address)\s+(is\s+)?(required|needed|must)`),
	regexp.MustCompile(`(?i)\b(please\s+)?(provide|send|submit|attach|upload)\s+(us\s+)?(with\s+)?(a\s+)?(certified\s+)?(copy\s+of\s+)?(your\s+)?(id\b|identity\s+document|id\s+(document|number|card)|passport|proof\s+of\s+identity)`),
	regexp.MustCompile(`(?i)\bbefore\s+we\s+can\s+(process|respond|action|confirm|answer)[^.]{0,60}\b(verify|confirm)\s+your\s+identity`),
}

// conditionalHoldsPattern: "if we hold", "we may hold" and the like are not an answer.
var conditionalHoldsPattern = regexp.MustCompile(`(?i)\b(if|whether|should|may|might|could)\s+(we\s+)?(hold|have|process|store)\b`)

// ClassifyForStage classifies a reply to a request in the given pipeline
// step. A removal request's reply is classified exactly as before.
func ClassifyForStage(email *Email, stage history.Stage) ClassifiedResponse {
	if stage == history.StageCheck {
		return ClassifyCheckReply(email)
	}
	return ClassifyResponse(email)
}

// ClassifyCheckReply classifies a reply to a check. It runs the usual
// classifier first, so bounces and "we hold nothing" replies are judged as
// always, then looks in the broker's own words (quoted text is dropped, as
// our letter asks exactly these questions) for "we hold information about
// you" and "send us proof of identity".
func ClassifyCheckReply(email *Email) ClassifiedResponse {
	r := ClassifyResponse(email)
	if r.Type == ResponseBounced || (r.Type == ResponseSuccess && r.Reason != "" && strings.Contains(r.Reason, "Test email")) {
		return r
	}
	own := strings.ToLower(noDataReplyText(emailBody(email)))
	subject := strings.ToLower(email.Subject)
	holds := anyPattern(holdsDataPatterns, own) || anyPattern(holdsDataPatterns, subject)
	identity := anyPattern(identityPatterns, own)

	if r.Type == ResponseNoData {
		if holds {
			// "We hold nothing" and "we hold your data" in one reply: a person decides.
			r.NeedsReview, r.Confidence = true, 0.4
		}
		return r
	}
	switch {
	case holds:
		r.Type, r.Confidence, r.NeedsReview = ResponseHoldsData, 0.8, false
		r.Reason = "The broker says it holds information about you"
		if conditionalHoldsPattern.MatchString(own) || anyPattern(rejectionPatterns, own) {
			r.Confidence, r.NeedsReview = 0.5, true
		}
		if identity {
			r.Reason += " (it also asks for proof of identity)"
		}
	case identity:
		r.Type, r.Confidence, r.NeedsReview = ResponseIdentityRequired, 0.8, false
		r.Reason = "The broker wants proof of identity before it answers"
	}
	return r
}

// checkStatusFor is the pipeline status a classified reply moves a check to,
// and whether it moves it at all. A reply that needs review moves nothing:
// a person decides.
func checkStatusFor(r ClassifiedResponse) (history.PipelineStatus, bool) {
	if r.NeedsReview {
		return "", false
	}
	switch r.Type {
	case ResponseHoldsData:
		return history.PipelineCheckHoldsData, true
	case ResponseIdentityRequired, ResponseFormRequired, ResponseConfirmationRequired:
		return history.PipelineCheckNeedsYou, true
	case ResponseRejected:
		return history.PipelineRejected, true
	}
	return "", false
}
