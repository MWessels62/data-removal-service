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
