package web

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/imaptest"
)

// A broker's reply from a subdomain of its address (Intelius answers from
// verifications.intelius.com) is matched to it and moves its request, where
// it used to be dropped before being classified.
func TestInboxScanMatchesBrokerSubdomain(t *testing.T) {
	s := withInbox(t, imapServer(t,
		[3]string{"privacy@verifications.intelius.com", "Your privacy request",
			"Thank you for contacting us. We do not have any records about you in our database, so there is nothing to remove."},
	))
	s.brokers().Brokers = append(s.brokers().Brokers,
		broker.Broker{ID: "intelius", Name: "Intelius", Email: "privacy@intelius.com", Website: "https://www.intelius.com", Region: "us", Category: "people-search"})
	if err := s.historyStore.Add(&history.Record{ProfileID: "default", BrokerID: "intelius", BrokerName: "Intelius",
		Email: "privacy@intelius.com", Template: "custom", Status: history.StatusSent, SentAt: time.Now().AddDate(0, 0, -2)}); err != nil {
		t.Fatal(err)
	}

	if body := do(t, s, http.MethodPost, "/api/inbox/scan", true).Body.String(); !strings.Contains(body, "Found 1 broker email") {
		t.Fatalf("scan: %s", body)
	}
	got, err := s.historyStore.GetBrokerResponses("default", "", false, 10)
	if err != nil || len(got) != 1 {
		t.Fatalf("stored %d replies (%v)", len(got), err)
	}
	if got[0].BrokerID != "intelius" || got[0].ResponseType != "no_data_held" || got[0].NeedsReview {
		t.Errorf("reply = broker %q type %q review %v", got[0].BrokerID, got[0].ResponseType, got[0].NeedsReview)
	}
	latest, err := s.historyStore.LatestRequests("default")
	if err != nil || len(latest) != 1 || latest[0].PipelineStatus != history.PipelineNoData {
		t.Errorf("Intelius pipeline = %+v (%v), want no_data_held", latest, err)
	}
}

// A reply from a sister domain listed in reply_domains is matched too
// (CrossCheck's privacy notice uses cconline.co.za beside crosscheckonline.co.za).
func TestInboxScanMatchesReplyDomains(t *testing.T) {
	s := withInbox(t, imapServer(t,
		[3]string{"info.officer@cconline.example", "Your request", "We have no data linked to your email."},
	))
	s.brokers().Brokers = append(s.brokers().Brokers,
		broker.Broker{ID: "cc", Name: "CC Bureau", Email: "info.officer@ccmain.example", Region: "global", ReplyDomains: []string{"cconline.example"}})
	if err := s.historyStore.Add(&history.Record{ProfileID: "default", BrokerID: "cc", BrokerName: "CC Bureau",
		Email: "info.officer@ccmain.example", Template: "custom", Status: history.StatusSent, SentAt: time.Now().AddDate(0, 0, -2)}); err != nil {
		t.Fatal(err)
	}
	if body := do(t, s, http.MethodPost, "/api/inbox/scan", true).Body.String(); !strings.Contains(body, "Found 1 broker email") {
		t.Fatalf("scan: %s", body)
	}
	latest, err := s.historyStore.LatestRequests("default")
	if err != nil || len(latest) != 1 || latest[0].PipelineStatus != history.PipelineNoData {
		t.Errorf("CC pipeline = %+v (%v), want no_data_held", latest, err)
	}
}

// A reply to a plus-addressed check is matched by its tag even from a
// domain no broker is known by.
func TestInboxScanMatchesPlusTag(t *testing.T) {
	srv := imaptest.Start(t, false)
	srv.DeliverTo(t, "INBOX", "officer@ticketing.example", "me+za-bureau@example.com", "Your request", "We have no data linked to your email.")
	s := withInbox(t, srv.Inbox)
	s.brokers().Brokers = append(s.brokers().Brokers,
		broker.Broker{ID: "za-bureau", Name: "ZA Bureau", Email: "io@za-bureau.example", Region: "global"})
	if body := do(t, s, http.MethodPost, "/api/inbox/scan", true).Body.String(); !strings.Contains(body, "Found 1 broker email") {
		t.Fatalf("scan: %s", body)
	}
	got, _ := s.historyStore.GetBrokerResponses("default", "", false, 10)
	if len(got) != 1 || got[0].BrokerID != "za-bureau" {
		t.Errorf("replies = %+v", got)
	}
}
