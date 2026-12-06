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
	if b, ok := brokerForHelpdesk(brokers, domain); ok {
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

// helpdeskDomains host one subdomain per customer, named after it: Spokeo
// answers from spokeo.zendesk.com.
var helpdeskDomains = []string{"zendesk.com", "freshdesk.com", "zohodesk.com", "helpscoutapp.com"}

// brokerForHelpdesk matches a sender on a helpdesk platform to the broker
// whose own domain starts with the same name (spokeo.zendesk.com → the
// broker at spokeo.com). Only an unambiguous match counts: one broker.
func brokerForHelpdesk(brokers map[string]broker.Broker, domain string) (broker.Broker, bool) {
	for _, h := range helpdeskDomains {
		name, ok := strings.CutSuffix(domain, "."+h)
		if !ok || name == "" || strings.Contains(name, ".") {
			continue
		}
		var found broker.Broker
		n := 0
		for d, b := range brokers {
			if strings.HasPrefix(d, name+".") && strings.Count(d, ".") <= 2 && (n == 0 || b.ID != found.ID) {
				found, n = b, n+1
			}
		}
		if n == 1 {
			return found, true
		}
	}
	return broker.Broker{}, false
}

// brokerForPlusTag reads the broker from a plus-addressed local part
// ("you+experian-south-africa").
func brokerForPlusTag(byID map[string]broker.Broker, local string) (broker.Broker, bool) {
	_, tag, ok := strings.Cut(local, "+")
	if !ok || tag == "" {
		return broker.Broker{}, false
	}
	b, ok := byID[strings.ToLower(tag)]
	return b, ok
}
