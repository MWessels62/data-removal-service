package broker

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// SiteSearchCategory is the one category whose brokers have a public search
// page, so you can look yourself up on them before asking for removal.
const SiteSearchCategory = "people-search"

// maxListingURL caps a recorded listing link. Real ones are a few hundred
// characters at most.
const maxListingURL = 2048

// SiteSearchable reports whether you can check b by searching its site: a
// people-search broker with a website or opt-out page on file.
func (b Broker) SiteSearchable() bool {
	return b.Category == SiteSearchCategory && (b.Website != "" || b.OptOutURL != "")
}

// SearchURL is where to start a search of b's site: its website, else its
// opt-out page.
func (b Broker) SearchURL() string {
	if b.Website != "" {
		return b.Website
	}
	return b.OptOutURL
}

// CheckListingURL validates a link to the page b's site lists you on and
// returns it trimmed. It must be http(s), carry no user name or password, and
// be on b's own site (its website or opt-out host, or a subdomain of one),
// so a mistyped or pasted link from another site isn't kept as evidence.
func (b Broker) CheckListingURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("give the link to the page that lists you")
	}
	if len(raw) > maxListingURL {
		return "", fmt.Errorf("the link is longer than %d characters", maxListingURL)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("the link must be a full web address starting with https://")
	}
	if u.User != nil {
		return "", fmt.Errorf("the link must not contain a user name or password")
	}
	host := bareHost(u.Hostname())
	var known []string
	for _, site := range []string{b.Website, b.OptOutURL} {
		su, err := url.Parse(site)
		if err != nil || su.Hostname() == "" {
			continue
		}
		h := bareHost(su.Hostname())
		if host == h || strings.HasSuffix(host, "."+h) {
			return raw, nil
		}
		if !slices.Contains(known, h) {
			known = append(known, h)
		}
	}
	if len(known) == 0 {
		return "", fmt.Errorf("%s has no website on file to check the link against", b.Name)
	}
	return "", fmt.Errorf("the link is on %s, not on %s's site (%s)", host, b.Name, strings.Join(known, ", "))
}

// bareHost lower-cases a host name and drops a leading "www.".
func bareHost(h string) string {
	return strings.TrimPrefix(strings.ToLower(h), "www.")
}
