package inbox

import (
	"testing"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
)

func TestBrokerForDomain(t *testing.T) {
	m := NewMonitor(config.InboxConfig{}, []broker.Broker{
		{ID: "intelius", Name: "Intelius", Email: "privacy@intelius.com", Website: "https://www.intelius.com"},
		{ID: "za", Name: "ZA Bureau", Email: "privacy@bureau.co.za"},
		{ID: "gmailer", Name: "Uses Gmail", Email: "someone@gmail.com"},
	})
	for domain, want := range map[string]string{
		"intelius.com":               "intelius",
		"verifications.intelius.com": "intelius",
		"A.B.Intelius.COM.":          "intelius",
		"bureau.co.za":               "za",
		"mail.bureau.co.za":          "za",
		"gmail.com":                  "gmailer", // an exact match still counts
		"mail.gmail.com":             "",        // never as a parent
		"notintelius.com":            "",
		"intelius.com.attacker.test": "",
		"co.za":                      "",
		"other.co.za":                "",
		"com":                        "",
		"":                           "",
	} {
		b, ok := brokerForDomain(m.brokers, domain)
		if got := b.ID; got != want || ok != (want != "") {
			t.Errorf("brokerForDomain(%q) = %q, %v; want %q", domain, got, ok, want)
		}
	}
}

func TestBrokerForDomainUsesReplyDomains(t *testing.T) {
	m := NewMonitor(config.InboxConfig{}, []broker.Broker{
		{ID: "cc", Name: "CC Bureau", Email: "io@ccmain.example", ReplyDomains: []string{"cconline.example"}},
		{ID: "sneaky", Name: "Sneaky", Email: "a@sneaky.example", ReplyDomains: []string{"gmail.com"}}, // never loaded like this, but guarded anyway
	})
	for domain, want := range map[string]string{
		"ccmain.example":        "cc",
		"cconline.example":      "cc",
		"mail.cconline.example": "cc",
		"gmail.com":             "",
		"other.example":         "",
	} {
		b, _ := brokerForDomain(m.brokers, domain)
		if b.ID != want {
			t.Errorf("brokerForDomain(%q) = %q, want %q", domain, b.ID, want)
		}
	}
}

func TestBrokerForHelpdeskDomain(t *testing.T) {
	m := NewMonitor(config.InboxConfig{}, []broker.Broker{
		{ID: "spokeo", Name: "Spokeo", Email: "privacy@spokeo.com", Website: "https://www.spokeo.com"},
		{ID: "acme-us", Name: "Acme US", Email: "privacy@acme.com"},
		{ID: "acme-eu", Name: "Acme EU", Email: "privacy@acme.eu"},
	})
	for domain, want := range map[string]string{
		"spokeo.zendesk.com":      "spokeo",
		"spokeo.freshdesk.com":    "spokeo",
		"acme.zendesk.com":        "", // two brokers named acme: ambiguous
		"unknown.zendesk.com":     "",
		"zendesk.com":             "",
		"mail.spokeo.zendesk.com": "",
	} {
		b, _ := brokerForDomain(m.brokers, domain)
		if b.ID != want {
			t.Errorf("brokerForDomain(%q) = %q, want %q", domain, b.ID, want)
		}
	}
}
