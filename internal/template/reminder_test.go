package template

import (
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/broker"
)

func TestCheckReminderIsTheCheckMarkedAsAReminder(t *testing.T) {
	engine, err := NewEngine()
	if err != nil {
		t.Fatal(err)
	}
	b := broker.Broker{ID: "za", Name: "ZA Bureau", Email: "io@za.example", Countries: []string{"ZA"}}
	first := time.Date(2026, 10, 26, 9, 0, 0, 0, time.UTC)
	check, err := engine.RenderCheck(CheckPOPIA, fullProfile(), b)
	if err != nil {
		t.Fatal(err)
	}
	rem, err := engine.RenderCheckReminder(CheckPOPIA, fullProfile(), b, first)
	if err != nil {
		t.Fatal(err)
	}
	if rem.Subject != "Reminder: "+check.Subject {
		t.Errorf("subject = %q", rem.Subject)
	}
	if !strings.HasPrefix(rem.Body, "I sent you the request below on 26 October 2026") || !strings.HasSuffix(rem.Body, check.Body) {
		t.Errorf("body:\n%s", rem.Body)
	}
	if l := leaked(rem.Subject + rem.Body); len(l) > 0 {
		t.Errorf("the reminder leaks %v", l)
	}
}

func TestRenderMinimalRemovalLetter(t *testing.T) {
	engine, err := NewEngine()
	if err != nil {
		t.Fatal(err)
	}
	b := broker.Broker{ID: "acme", Name: "Acme", Email: "privacy@acme.example"}
	for _, tmpl := range []string{"gdpr", "ccpa", "generic"} {
		mail, err := engine.RenderMinimal(tmpl, fullProfile(), b)
		if err != nil {
			t.Fatalf("%s: %v", tmpl, err)
		}
		if !strings.Contains(mail.Body, "thandi@example.invalid") {
			t.Errorf("%s: the minimal letter has no email", tmpl)
		}
		if l := leaked(mail.Subject + mail.Body); len(l) > 0 {
			t.Errorf("%s: the minimal letter leaks %v", tmpl, l)
		}
	}
}
