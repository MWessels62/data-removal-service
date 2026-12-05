package template

import (
	"strings"
	"testing"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
)

// fullProfile has every field filled in, so a test can see which ones leak.
func fullProfile() config.Profile {
	return config.Profile{
		FirstName: "Thandi", MiddleName: "Nomsa", LastName: "Testperson",
		Email:             "thandi@example.invalid",
		AdditionalEmails:  []string{"old.thandi@example.invalid"},
		NameVariants:      []string{"T. Testperson"},
		PreviousAddresses: []string{"9 Old Road, Durban"},
		Address:           "1 Test Street", City: "Cape Town", State: "Western Cape", ZipCode: "8001", Country: "ZA",
		Phone: "+27 21 000 0000", AdditionalPhones: []string{"+27 82 000 0000"},
		DateOfBirth: "1990-01-01",
	}
}

// leaked lists the non-minimal profile values that appear in text.
func leaked(text string) []string {
	var out []string
	for _, v := range []string{"1 Test Street", "Cape Town", "Western Cape", "8001", "+27 21", "+27 82", "1990-01-01", "old.thandi", "9 Old Road", "Durban"} {
		if strings.Contains(text, v) {
			out = append(out, v)
		}
	}
	return out
}

func TestCheckLettersCarryOnlyNameAndEmail(t *testing.T) {
	e, err := NewEngine()
	if err != nil {
		t.Fatal(err)
	}
	b := broker.Broker{ID: "acme", Name: "Acme Data", Email: "privacy@acme.example"}
	for _, tmpl := range CheckTemplates {
		mail, err := e.RenderCheck(tmpl, fullProfile(), b)
		if err != nil {
			t.Fatalf("%s: %v", tmpl, err)
		}
		if l := leaked(mail.Subject + mail.Body); len(l) > 0 {
			t.Errorf("%s leaked %v", tmpl, l)
		}
		for _, want := range []string{"Thandi Nomsa Testperson", "thandi@example.invalid", "Acme Data", "Also known as: T. Testperson"} {
			if !strings.Contains(mail.Body, want) {
				t.Errorf("%s is missing %q", tmpl, want)
			}
		}
	}
}

func TestCheckLetterSubjectsAndLaws(t *testing.T) {
	e, _ := NewEngine()
	b := broker.Broker{ID: "acme", Name: "Acme Data"}
	for tmpl, want := range map[string][2]string{
		CheckPOPIA:   {"POPIA section 23(1)(a) request", "section 23(1)(a)"},
		CheckGDPR:    {"GDPR Article 15 request", "Article 15(1)"},
		CheckGeneric: {"Request: please confirm whether you hold", "whether you hold any personal information"},
	} {
		mail, err := e.RenderCheck(tmpl, fullProfile(), b)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(mail.Subject, want[0]) || !strings.Contains(mail.Body, want[1]) {
			t.Errorf("%s: subject %q / body missing %q", tmpl, mail.Subject, want[1])
		}
	}
	if mail, _ := e.RenderCheck(CheckGeneric, fullProfile(), b); strings.Contains(mail.Body, "POPIA") || strings.Contains(mail.Body, "GDPR") {
		t.Error("the generic check must not name a law")
	}
}

func TestRenderCheckDropsFieldsEvenWhenTheTemplateAsksForThem(t *testing.T) {
	e, _ := NewEngine()
	if err := e.SetCustom("Subject: test\n\nName {{.FullName}} / Address {{.Address}} {{.City}} {{.ZipCode}} / Phone {{.Phone}} {{.OtherPhones}} / DOB {{.DateOfBirth}} / Other {{.OtherEmails}} {{.OtherAddresses}}"); err != nil {
		t.Fatal(err)
	}
	mail, err := e.RenderCheck(CustomName, fullProfile(), broker.Broker{Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	if l := leaked(mail.Body); len(l) > 0 {
		t.Errorf("RenderCheck let a template pull in %v: %s", l, mail.Body)
	}
	if !strings.Contains(mail.Body, "Name Thandi Nomsa Testperson") {
		t.Errorf("the name should still be there: %s", mail.Body)
	}
	// Render (the removal path) is unchanged and still gets every field.
	full, _ := e.Render(CustomName, fullProfile(), broker.Broker{Name: "Acme"})
	if !strings.Contains(full.Body, "1 Test Street") {
		t.Error("Render should keep the full profile for removal requests")
	}
}

func TestCheckTemplateFor(t *testing.T) {
	for _, c := range []struct {
		b    broker.Broker
		want string
	}{
		{broker.Broker{Countries: []string{"ZA"}, Region: "global"}, CheckPOPIA},
		{broker.Broker{Countries: []string{" za "}}, CheckPOPIA},
		{broker.Broker{Countries: []string{"NA", "ZA"}, Region: "eu"}, CheckPOPIA},
		{broker.Broker{Region: "eu"}, CheckGDPR},
		{broker.Broker{Region: "EU", Countries: []string{"DE"}}, CheckGDPR},
		{broker.Broker{Region: "us"}, CheckGeneric},
		{broker.Broker{Region: "global"}, CheckGeneric},
	} {
		if got := CheckTemplateFor(c.b); got != c.want {
			t.Errorf("CheckTemplateFor(%+v) = %s, want %s", c.b, got, c.want)
		}
	}
	for _, name := range CheckTemplates {
		if !IsCheckTemplate(name) {
			t.Errorf("%s should be a check template", name)
		}
	}
	for _, name := range []string{"gdpr", "ccpa", "generic", CustomName, ""} {
		if IsCheckTemplate(name) {
			t.Errorf("%q is not a check template", name)
		}
	}
}
