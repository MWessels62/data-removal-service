package inbox

import (
	"strings"
)

// Sender authentication results, as stored with a reply (history
// broker_responses.sender_auth). Anyone can put privacy@broker.com in a From
// line, so a reply only decides a broker's status on its own when the
// mailbox provider vouched for the sender.
const (
	SenderVerified  = "pass" // DMARC or an aligned DKIM signature passed
	SenderFailed    = "fail" // checked, and nothing vouched for the From domain
	SenderUnchecked = "none" // the provider added no Authentication-Results
	// "" is a reply stored before senders were checked.
)

// SenderUnverified reports whether a reply's sender could not be confirmed,
// so it needs a person's review before it changes anything.
func SenderUnverified(auth string) bool {
	return auth == SenderFailed || auth == SenderUnchecked
}

// ReadSenderAuth reads the Authentication-Results header the receiving mail
// provider added (RFC 8601) and says whether it vouches for fromDomain.
//
// Only the topmost header counts: it is the one the user's own provider
// added on delivery. Anything below it came with the message and could
// have been written by the sender.
//
// It passes when DMARC passed for the From domain, or a DKIM signature from
// the From domain (or a parent or subdomain of it) checked out. SPF alone
// doesn't count: it vouches for the envelope sender, which needn't be the
// address the reader sees.
func ReadSenderAuth(topmost, fromDomain string) string {
	if strings.TrimSpace(topmost) == "" {
		return SenderUnchecked
	}
	from := strings.ToLower(strings.TrimSpace(fromDomain))
	parts := strings.Split(topmost, ";")
	for _, res := range parts[1:] { // parts[0] is the provider's own name
		method, result, props := parseAuthResult(res)
		if result != "pass" {
			continue
		}
		switch method {
		case "dmarc":
			if d := props["header.from"]; d == "" || domainsAligned(d, from) {
				return SenderVerified
			}
		case "dkim":
			d := props["header.d"]
			if d == "" {
				if i := props["header.i"]; strings.Contains(i, "@") {
					d = i[strings.LastIndexByte(i, '@')+1:]
				}
			}
			if d != "" && domainsAligned(d, from) {
				return SenderVerified
			}
		}
	}
	return SenderFailed
}

// parseAuthResult splits one "method=result (comment) key=value ..." entry.
func parseAuthResult(s string) (method, result string, props map[string]string) {
	props = map[string]string{}
	// Drop (comments), which may hold spaces and "=".
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch {
		case r == '(':
			depth++
		case r == ')' && depth > 0:
			depth--
		case depth == 0:
			b.WriteRune(r)
		}
	}
	for i, f := range strings.Fields(b.String()) {
		k, v, ok := strings.Cut(f, "=")
		if !ok {
			continue
		}
		k, v = strings.ToLower(k), strings.ToLower(strings.Trim(v, `"`))
		if i == 0 {
			method, result = k, v
			continue
		}
		props[k] = v
	}
	return method, result, props
}

// domainsAligned reports whether a and b are the same domain or one is a
// subdomain of the other (DMARC's relaxed alignment, without a public
// suffix list: a bare top-level domain never aligns).
func domainsAligned(a, b string) bool {
	a, b = strings.TrimSuffix(a, "."), strings.TrimSuffix(b, ".")
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	short, long := a, b
	if len(short) > len(long) {
		short, long = long, short
	}
	return strings.Contains(short, ".") && strings.HasSuffix(long, "."+short)
}
