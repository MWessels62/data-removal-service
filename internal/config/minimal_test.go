package config

import (
	"strings"
	"testing"
)

func TestProfileMinimalKeepsOnlyNamesAndEmail(t *testing.T) {
	p := Profile{
		FirstName: "Thandi", MiddleName: "Nomsa", LastName: "Testperson", Email: "thandi@example.invalid",
		NameVariants: []string{"T. Testperson"}, AdditionalEmails: []string{"old@example.invalid"},
		PreviousAddresses: []string{"9 Old Road"}, Address: "1 Test Street", City: "Cape Town", State: "WC",
		ZipCode: "8001", Country: "ZA", Phone: "+27", AdditionalPhones: []string{"+27 82"}, DateOfBirth: "1990-01-01",
	}
	m := p.Minimal()
	want := Profile{FirstName: "Thandi", MiddleName: "Nomsa", LastName: "Testperson", Email: "thandi@example.invalid", NameVariants: []string{"T. Testperson"}}
	if m.FullName() != want.FullName() || m.Email != want.Email || len(m.NameVariants) != 1 || m.NameVariants[0] != "T. Testperson" {
		t.Fatalf("Minimal() = %+v", m)
	}
	if m.Address != "" || m.City != "" || m.State != "" || m.ZipCode != "" || m.Country != "" || m.Phone != "" || m.DateOfBirth != "" ||
		len(m.AdditionalEmails) != 0 || len(m.AdditionalPhones) != 0 || len(m.PreviousAddresses) != 0 {
		t.Fatalf("Minimal() kept more than names and email: %+v", m)
	}
	// It's a copy: changing it doesn't touch the real profile.
	m.NameVariants[0] = "changed"
	if p.NameVariants[0] != "T. Testperson" {
		t.Error("Minimal() shares the name-variant slice with the profile")
	}
}

func TestACheckLetterCannotBeTheRemovalTemplate(t *testing.T) {
	for _, tmpl := range []string{"access-popia", "ACCESS-gdpr", "access-generic"} {
		_, err := Load(writeTestConfig(t, minimalConfig+"options:\n  template: "+tmpl+"\n"))
		if err == nil || !strings.Contains(err.Error(), "check letter") {
			t.Errorf("template %q: want a load error naming the check letter, got %v", tmpl, err)
		}
	}
}
