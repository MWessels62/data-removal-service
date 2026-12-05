package evidence

import (
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/history"
	emailtmpl "github.com/drumandbytes/delistd/internal/template"
)

func TestCheckLettersAreCitedAndReconstructedAsSent(t *testing.T) {
	now := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	db := &broker.BrokerDatabase{Brokers: []broker.Broker{
		{ID: "za", Name: "ZA Bureau", Email: "io@za.example", Countries: []string{"ZA"}},
		{ID: "eu", Name: "EU Broker", Email: "dpo@eu.example", Region: "eu"},
	}}
	requests := []history.Record{
		{BrokerID: "za", Template: emailtmpl.CheckPOPIA, Stage: history.StageCheck, Status: history.StatusSent, SentAt: now.AddDate(0, 0, -40)},
		{BrokerID: "eu", Template: emailtmpl.CheckGDPR, Stage: history.StageCheck, Status: history.StatusSent, SentAt: now.AddDate(0, 0, -10)},
	}
	rep := Build(testProfile(), requests, nil, db, testEngine(t), time.Time{}, now)

	za := findBroker(t, rep, "za")
	if !strings.Contains(za.Requests[0].LegalBasis, "section 23(1)(a)") {
		t.Errorf("POPIA check cited as %q", za.Requests[0].LegalBasis)
	}
	body := za.Requests[0].RenderedBody
	if body == "" || !strings.Contains(body, "Jane Doe") {
		t.Fatalf("check not reconstructed: %q", body)
	}
	// testProfile has an address, city and date of birth; the check never carried them.
	for _, private := range []string{"1 Main St", "Riga", "1990-01-01"} {
		if strings.Contains(body, private) {
			t.Errorf("reconstructed check shows %q, which was never sent", private)
		}
	}
	if !za.CheckPastDeadline {
		t.Error("a POPIA check unanswered after 40 days is past its 30-day due date")
	}

	eu := findBroker(t, rep, "eu")
	if !strings.Contains(eu.Requests[0].LegalBasis, "Article 15") {
		t.Errorf("GDPR check cited as %q", eu.Requests[0].LegalBasis)
	}
	if want := now.AddDate(0, 0, -10).AddDate(0, 1, 0); eu.CheckDeadlineDate == nil || !eu.CheckDeadlineDate.Equal(want) {
		t.Errorf("GDPR check due %v, want one month: %v", eu.CheckDeadlineDate, want)
	}
}
