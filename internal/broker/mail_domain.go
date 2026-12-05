package broker

import (
	"regexp"
	"strings"
)

// domainRe is a plain domain name: dot-separated labels, no scheme or path.
var domainRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// sharedMailDomains are mail providers anyone can have an address at.
var sharedMailDomains = map[string]bool{
	"gmail.com": true, "googlemail.com": true, "outlook.com": true, "hotmail.com": true,
	"live.com": true, "yahoo.com": true, "aol.com": true, "icloud.com": true,
	"protonmail.com": true, "proton.me": true, "gmx.com": true, "mail.com": true,
}

// SharedMailDomain reports whether d is a mail provider anyone can use, so
// mail from it says nothing about which broker sent it.
func SharedMailDomain(d string) bool { return sharedMailDomains[NormalizeDomain(d)] }

// NormalizeDomain lower-cases a domain and drops spaces, a leading "@" and a
// trailing dot.
func NormalizeDomain(d string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(d)), "@"), ".")
}
