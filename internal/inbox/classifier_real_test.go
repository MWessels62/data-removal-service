package inbox

import (
	"testing"

	"github.com/drumandbytes/delistd/internal/history"
)

// Paraphrased from real replies; no personal details.
func TestRealReplies(t *testing.T) {
	for _, tc := range []struct {
		name, subject, body string
		stage               history.Stage
		want                ResponseType
		review              bool
	}{
		{"spokeo suppressed listing", "Re: GDPR Data Erasure Request",
			"Dear Requester, Spokeo regards your inquiry as a request to have your Public Information removed from the public listings. As such, Spokeo has suppressed from public display on Spokeo.com the Public Information it believes to be associated with you. Please allow 24-72 hours to see this reflect on our site. Should you find another listing in the future, the fastest way is our self-service tool at www.spokeo.com/optout.",
			history.StageRemove, ResponseSuccess, false},
		{"spokeo ticket acknowledgement", "Inquiry Received: GDPR Data Erasure Request (ID #123)",
			"This is an automated response confirming that your inquiry (#123) has been received by the Customer Care team. Please expect a response via email within 3-5 business days. If you are looking to opt out quickly, please visit spokeo.com/optout for self service options.",
			history.StageRemove, ResponsePending, false},
		{"transunion asks for ID", "Automatic reply: POPIA section 23(1)(a) request",
			"Dear Sir/Madam, Thank you for submitting your email request. This email channel is dedicated only to Privacy-related queries. To help us respond promptly, kindly reply to this email with the following details: a. Full name and surname b. ID number c. Contact number (optional) d. A brief description of your request e. Supporting documents (please attach)",
			history.StageCheck, ResponseIdentityRequired, false},
		{"tpn case created", "Case Created [#1234] POPIA section 23(1)(a) request",
			"Hello, Case #1234 regarding your request was created. A member of our Client Support team will be reviewing the information you have provided and will be in contact with you to follow up on your case.",
			history.StageCheck, ResponsePending, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ClassifyForStage(&Email{Subject: tc.subject, Body: tc.body}, tc.stage)
			if got.Type != tc.want || got.NeedsReview != tc.review {
				t.Errorf("got %s review=%v (%.2f), want %s review=%v", got.Type, got.NeedsReview, got.Confidence, tc.want, tc.review)
			}
		})
	}
}
