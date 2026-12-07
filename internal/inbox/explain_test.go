package inbox

import "testing"

func TestExplainShowsTheWordingThatCounted(t *testing.T) {
	body := "Hello,\n\nWe were unable to find a record associated with this email address.\n\nKind regards"
	ex := Explain("Your privacy request", body, ResponseNoData)
	if len(ex.Phrases) != 1 || len(ex.Body) != 1 {
		t.Fatalf("want one phrase and one span, got %+v", ex)
	}
	got := body[ex.Body[0].Start:ex.Body[0].End]
	if got != "unable to find a record associated with this email" {
		t.Errorf("span = %q", got)
	}
	if ex.Phrases[0] != got {
		t.Errorf("phrase = %q", ex.Phrases[0])
	}
}

func TestExplainSubjectAndMergedSpans(t *testing.T) {
	// Two success patterns overlap on "suppressed from public display".
	body := "Spokeo has suppressed from public display the information."
	ex := Explain("Opt-out completed", body, ResponseSuccess)
	if len(ex.Subject) != 1 {
		t.Errorf("subject spans = %+v", ex.Subject)
	}
	if len(ex.Body) != 1 {
		t.Errorf("overlapping matches should merge, got %+v", ex.Body)
	}
	if len(ex.Phrases) < 2 || ex.Phrases[0] != "Opt-out completed" {
		t.Errorf("subject phrase should come first, got %q", ex.Phrases)
	}
}

func TestExplainNothingForUnknown(t *testing.T) {
	ex := Explain("Hi", "We have removed your data.", ResponseUnknown)
	if len(ex.Phrases) != 0 || len(ex.Body) != 0 {
		t.Errorf("unknown has no patterns, got %+v", ex)
	}
}

func TestExplainCapsPhrases(t *testing.T) {
	body := "Your request has been received. We will get back to you. Please allow 30 days. " +
		"Ticket has been created. Thank you for contacting us. Your request is being processed."
	ex := Explain("", body, ResponsePending)
	if len(ex.Phrases) > maxPhrases {
		t.Errorf("phrases = %d, want at most %d", len(ex.Phrases), maxPhrases)
	}
	if len(ex.Body) <= maxPhrases {
		t.Errorf("every match should still be highlighted, got %d spans", len(ex.Body))
	}
}
