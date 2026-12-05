package broker

import (
	"strings"
	"testing"
)

func TestSiteSearchable(t *testing.T) {
	for _, c := range []struct {
		b    Broker
		want bool
	}{
		{Broker{Category: "people-search", Website: "https://a.example"}, true},
		{Broker{Category: "people-search", OptOutURL: "https://a.example/optout"}, true},
		{Broker{Category: "people-search"}, false},
		{Broker{Category: "marketing", Website: "https://a.example"}, false},
	} {
		if got := c.b.SiteSearchable(); got != c.want {
			t.Errorf("%+v: SiteSearchable = %v", c.b, got)
		}
	}
}

func TestCheckListingURL(t *testing.T) {
	b := Broker{Name: "Peeps", Website: "https://www.peeps.example", OptOutURL: "https://privacy.peepsco.example/optout"}
	for _, ok := range []string{
		"https://www.peeps.example/name/jane-doe/123",
		"https://peeps.example/p/1",
		"http://app.peeps.example/p/1",
		"  https://privacy.peepsco.example/record/9  ",
		"https://eu.privacy.peepsco.example/record/9",
	} {
		if got, err := b.CheckListingURL(ok); err != nil || got != strings.TrimSpace(ok) {
			t.Errorf("CheckListingURL(%q) = %q, %v", ok, got, err)
		}
	}
	for in, wantErr := range map[string]string{
		"":                                    "give the link",
		"peeps.example/p/1":                   "full web address",
		"javascript:alert(1)":                 "full web address",
		"ftp://peeps.example/p":               "full web address",
		"https://user:pw@peeps.example/p":     "user name or password",
		"https://evilpeeps.example/p":         "not on Peeps's site",
		"https://peeps.example.attacker.test": "not on Peeps's site",
		"https://example/p":                   "not on Peeps's site",
		"https://peepsco.example/p":           "not on Peeps's site",
		"https://www.peeps.example/" + strings.Repeat("a", 2100): "longer than",
	} {
		if _, err := b.CheckListingURL(in); err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Errorf("CheckListingURL(%.60q) error = %v, want %q", in, err, wantErr)
		}
	}
	if _, err := (Broker{Name: "Bare"}).CheckListingURL("https://bare.example/p"); err == nil || !strings.Contains(err.Error(), "no website on file") {
		t.Errorf("a broker with no site accepted a link: %v", err)
	}
}

func TestReplyDomainsAreNormalisedAndChecked(t *testing.T) {
	db, err := Parse([]byte(`brokers:
  - id: cc
    name: CC Bureau
    email: io@ccmain.example
    region: global
    reply_domains: ["CCOnline.Example.", "@ccmail.example", "gmail.com", "not a domain", "https://x.example/", "ccmail.example"]
`))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(db.Brokers[0].ReplyDomains, ","); got != "cconline.example,ccmail.example" {
		t.Errorf("loaded reply_domains = %q", got)
	}
	problems := strings.Join(Broker{Name: "CC", ReplyDomains: []string{"ok.example", "gmail.com", "x y"}}.Problems(), "; ")
	if !strings.Contains(problems, `shared mail provider, which would claim everyone's mail: "gmail.com"`) || !strings.Contains(problems, `not a domain name: "x y"`) || strings.Contains(problems, "ok.example") {
		t.Errorf("problems = %s", problems)
	}
}
