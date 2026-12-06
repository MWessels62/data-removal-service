package evidence

import (
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
)

func TestComplaintPack(t *testing.T) {
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	sent := now.AddDate(0, 0, -45)
	requests := []history.Record{
		{BrokerID: "acme", Template: "gdpr", Status: history.StatusSent, SentAt: sent, Email: "privacy@acme.example"},
		{BrokerID: "globex", Template: "gdpr", Status: history.StatusSent, SentAt: now.AddDate(0, 0, -3)},
	}
	responses := []history.BrokerResponse{
		{BrokerID: "acme", ResponseType: "pending", EmailSubject: "We got your request", ReceivedAt: sent.AddDate(0, 0, 1)},
	}
	rep := Build(testProfile(), requests, responses, testBrokerDB(), testEngine(t), time.Time{}, now)
	cands := ComplaintCandidates(rep)
	if len(cands) != 1 || cands[0].BrokerID != "acme" {
		t.Fatalf("candidates = %+v", cands)
	}
	if _, err := BuildComplaint(testProfile(), rep, "globex", now); err == nil {
		t.Error("a broker still inside its deadline got a complaint")
	}
	c, err := BuildComplaint(testProfile(), rep, "acme", now)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"On " + sent.Format("2 January 2006"), "Acme Data", "only an automated acknowledgement", "failure to respond"} {
		if !strings.Contains(c.Reasons, want) {
			t.Errorf("reasons miss %q: %s", want, c.Reasons)
		}
	}
	html, err := RenderComplaintHTML(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Complaint about Acme Data", "add it yourself", "Doe", "Letter sent", "We got your request"} {
		if !strings.Contains(string(html), want) {
			t.Errorf("pack misses %q", want)
		}
	}
}
