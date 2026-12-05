package inbox

import (
	"strings"

	"github.com/drumandbytes/delistd/internal/broker"
)

// sharedMailDomains are mail providers anyone can have an address at. A few
// brokers list one as their contact address, so an exact match still counts,
// but a sender on a subdomain of one is never taken for that broker.
var sharedMailDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "outlook.com": true, "hotmail.com": true,
	"live.com": true, "yahoo.com": true, "aol.com": true, "icloud.com": true,
	"protonmail.com": true, "proton.me": true, "gmx.com": true, "mail.com": true,
}

// brokerForDomain finds the broker a sender domain belongs to: an exact match
// first, else the nearest parent domain on file, so a reply from
// verifications.intelius.com is Intelius's when intelius.com is on file.
// It stops before a bare top-level domain, and a shared mail provider is
// never matched as a parent.
func brokerForDomain(brokers map[string]broker.Broker, domain string) (broker.Broker, bool) {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if b, ok := brokers[domain]; ok {
		return b, true
	}
	for {
		i := strings.IndexByte(domain, '.')
		if i < 0 {
			return broker.Broker{}, false
		}
		domain = domain[i+1:]
		if !strings.Contains(domain, ".") || sharedMailDomains[domain] {
			return broker.Broker{}, false
		}
		if b, ok := brokers[domain]; ok {
			return b, true
		}
	}
}
