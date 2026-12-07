package inbox

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/emersion/go-imap"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
)

func TestReadSenderAuth(t *testing.T) {
	for _, c := range []struct {
		name, header, from, want string
	}{
		{"dmarc pass", "mx.google.com; dkim=pass header.i=@broker.example header.s=s1; spf=pass smtp.mailfrom=broker.example; dmarc=pass (p=REJECT sp=REJECT dis=NONE) header.from=broker.example", "broker.example", SenderVerified},
		{"aligned dkim from a subdomain", "mx.google.com; dkim=pass header.d=mail.broker.example", "broker.example", SenderVerified},
		{"helpdesk subdomain signed by the helpdesk", "mx.google.com; dkim=pass header.d=zendesk.com", "acme.zendesk.com", SenderVerified},
		{"dkim pass for another domain", "mx.google.com; dkim=pass header.d=attacker.test; dmarc=fail header.from=broker.example", "broker.example", SenderFailed},
		{"spf only", "mx.google.com; spf=pass smtp.mailfrom=broker.example", "broker.example", SenderFailed},
		{"look-alike domain", "mx.google.com; dkim=pass header.d=notbroker.example", "broker.example", SenderFailed},
		{"pass hidden in a comment", "mx.google.com; dkim=fail (dkim=pass header.d=broker.example) header.d=broker.example", "broker.example", SenderFailed},
		{"no header", "", "broker.example", SenderUnchecked},
		{"bare tld never aligns", "mx.google.com; dkim=pass header.d=example", "broker.example", SenderFailed},
	} {
		if got := ReadSenderAuth(c.header, c.from); got != c.want {
			t.Errorf("%s: ReadSenderAuth = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestParseMessageReadsOnlyTheTopmostAuthResults(t *testing.T) {
	m := NewMonitor(config.InboxConfig{}, nil)
	// The provider's own result sits on top; a forged one below it came
	// with the message.
	raw := "Authentication-Results: mx.google.com; dkim=fail header.d=broker.example; dmarc=fail header.from=broker.example\r\n" +
		"Authentication-Results: mx.google.com; dkim=pass header.d=broker.example; dmarc=pass header.from=broker.example\r\n" +
		"From: privacy@broker.example\r\nContent-Type: text/plain\r\n\r\nWe deleted your data.\r\n"
	msg, section := messageWith(raw)
	msg.Envelope.From = []*imap.Address{{MailboxName: "privacy", HostName: "broker.example"}}
	e, err := m.parseMessage(msg, section)
	if err != nil {
		t.Fatal(err)
	}
	if e.SenderAuth != SenderFailed {
		t.Errorf("SenderAuth = %q, want fail (the forged pass below must not count)", e.SenderAuth)
	}
}

func TestUnverifiedReplyWaitsForReview(t *testing.T) {
	store, err := history.NewStore(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	now := time.Now()
	for _, id := range []string{"real", "forged", "older"} {
		if err := store.Add(&history.Record{ProfileID: "jane", BrokerID: id, BrokerName: id, Email: "io@" + id + ".example", Status: history.StatusSent, SentAt: now.Add(-72 * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	reply := func(id, auth string) ClassifiedResponse {
		t.Helper()
		e := &Email{From: "io@" + id + ".example", BrokerID: id, BrokerName: id, Subject: "Done", Body: "We have deleted your personal data from our systems.",
			ReceivedAt: now.Add(-time.Hour), SenderAuth: auth}
		c, _, err := RecordReplyForProfile(store, e, "jane", false)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := reply("real", SenderVerified); c.Type != ResponseSuccess {
		t.Fatalf("verified reply read as %s", c.Type)
	}
	if c := reply("forged", SenderFailed); !c.NeedsReview {
		t.Error("an unverified reply doesn't need review")
	}
	reply("older", "") // stored before senders were checked: as before

	status := map[string]history.PipelineStatus{}
	latest, _ := store.LatestRequests("jane")
	for _, r := range latest {
		status[r.BrokerID] = r.PipelineStatus
	}
	if status["real"] != history.PipelineConfirmed || status["older"] != history.PipelineConfirmed {
		t.Errorf("verified replies didn't move the broker: %v", status)
	}
	if status["forged"] != history.PipelineEmailSent {
		t.Errorf("an unverified reply moved the broker to %s", status["forged"])
	}
	all, _ := store.GetBrokerResponses("jane", "", true, 10)
	var replies []history.BrokerResponse
	for _, r := range all {
		if r.BrokerID == "forged" {
			replies = append(replies, r)
		}
	}
	if len(replies) != 1 || replies[0].SenderAuth != SenderFailed {
		t.Fatalf("stored forged reply = %+v", replies)
	}
	// Accepting it applies it.
	if _, err := AcceptReview(store, "jane", replies[0].ID); err != nil {
		t.Fatal(err)
	}
	latest, _ = store.LatestRequests("jane")
	for _, r := range latest {
		if r.BrokerID == "forged" && r.PipelineStatus != history.PipelineConfirmed {
			t.Errorf("after Accept: %s", r.PipelineStatus)
		}
	}
}

func TestConfirmationLinkMatchesTheRealHost(t *testing.T) {
	urls := ExtractedURLs{ConfirmationURLs: []string{
		"https://evil.test/confirm?r=broker.example",
		"https://broker.example.attacker.test/confirm",
		"https://privacy.broker.example/confirm?t=1",
	}}
	if got := GetPrimaryConfirmationURL(urls, "broker.example"); got != "https://privacy.broker.example/confirm?t=1" {
		t.Errorf("picked %q", got)
	}
	for u, want := range map[string]bool{
		"https://broker.example/x":            true,
		"https://www.broker.example/x":        true,
		"https://evil.test/?r=broker.example": false,
		"https://notbroker.example/":          false,
		"javascript:alert(1)//broker.example": false,
		"https://gmail.com/x":                 false,
	} {
		if got := LinkOnDomain(u, "broker.example", "gmail.com"); got != want {
			t.Errorf("LinkOnDomain(%q) = %v", u, got)
		}
	}
}
