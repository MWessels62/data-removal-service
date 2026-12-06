package inbox

import "regexp"

// Patterns learned from real broker replies (December 2026). Each names the
// reply it came from; the tests hold paraphrased fixtures.
func init() {
	successPatterns = append(successPatterns,
		// Spokeo, answering a GDPR erasure request: "Spokeo has suppressed from
		// public display on Spokeo.com the Public Information it believes to be
		// associated with you". Its pointer to the opt-out page for future
		// listings is not a form you have to fill in now.
		regexp.MustCompile(`(?i)\b(has|have)\s+suppressed\s+(from\s+public\s+display\s+)?(on\s+\S+\s+)?(the\s+|your\s+)?(public\s+)?(information|listings?|records?|profiles?)`),
		regexp.MustCompile(`(?i)\bsuppressed\s+from\s+public\s+display\b`),
	)
	pendingPatterns = append(pendingPatterns,
		// Spokeo's ticket acknowledgement: "your inquiry (#123) has been received".
		regexp.MustCompile(`(?i)\b(inquiry|request|ticket|case|enquiry)\s*(\(#?\d+\)\s*|#\d+\s*)?has\s+been\s+received\b`),
		// TPN's case system: "Case #123 regarding ... was created", "will be in
		// contact with you to follow up on your case".
		regexp.MustCompile(`(?is)\bcase\s+#?\d+\b.{0,160}\bwas\s+created\b`),
		regexp.MustCompile(`(?i)\bwill\s+be\s+in\s+contact\s+with\s+you\s+to\s+follow\s+up\b`),
	)
	subjectPendingPatterns = append(subjectPendingPatterns,
		regexp.MustCompile(`(?i)^\s*(case\s+created|inquiry\s+received|enquiry\s+received)\b`),
	)
	identityPatterns = append(identityPatterns,
		// TransUnion South Africa's privacy auto-reply: "kindly reply to this
		// email with the following details: a. Full name and surname b. ID
		// number ... e. Supporting documents (please attach)".
		regexp.MustCompile(`(?is)\b(reply|respond)\b.{0,80}\bwith\s+the\s+following\s+(details|information)\b.{0,400}\b(id|identity)\s+number\b`),
		regexp.MustCompile(`(?i)\bsupporting\s+documents?\s*\(?\s*please\s+attach`),
	)
}
