package inbox

import (
	"strings"

	"github.com/drumandbytes/delistd/internal/broker"
)

// brokerForDomain finds the broker a sender domain belongs to: an exact match
// first, else the nearest parent domain on file, so a reply from
// verifications.intelius.com is Intelius's when intelius.com is on file.
// It stops before a bare top-level domain, and a shared mail provider is
// never matched as a parent. A broker's reply_domains are matched the same
// way as its own.
func brokerForDomain(brokers map[string]broker.Broker, domain string) (broker.Broker, bool) {
	domain = broker.NormalizeDomain(domain)
	if b, ok := brokers[domain]; ok {
		return b, true
	}
	for {
		i := strings.IndexByte(domain, '.')
		if i < 0 {
			return broker.Broker{}, false
		}
		domain = domain[i+1:]
		if !strings.Contains(domain, ".") || broker.SharedMailDomain(domain) {
			return broker.Broker{}, false
		}
		if b, ok := brokers[domain]; ok {
			return b, true
		}
	}
}
