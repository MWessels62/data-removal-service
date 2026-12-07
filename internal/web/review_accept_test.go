package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/smtptest"
)

func TestReviewPageAcceptMovesTheBroker(t *testing.T) {
	s := sendServer(t, smtptest.Start(t))
	now := time.Now()
	if err := s.historyStore.Add(&history.Record{ProfileID: "default", BrokerID: "spokeo", BrokerName: "Spokeo", Email: "privacy@spokeo.com",
		Template: "gdpr", Status: history.StatusSent, SentAt: now.AddDate(0, 0, -3)}); err != nil {
		t.Fatal(err)
	}
	reply := &history.BrokerResponse{ProfileID: "default", BrokerID: "spokeo", BrokerName: "Spokeo", ResponseType: "no_data_held",
		EmailSubject: "Re: request", EmailBody: "We were unable to find a record associated with this email.", Confidence: 0.5, NeedsReview: true, ReceivedAt: now.AddDate(0, 0, -1)}
	if err := s.historyStore.AddBrokerResponse(reply); err != nil {
		t.Fatal(err)
	}
	ack := &history.BrokerResponse{ProfileID: "default", BrokerID: "spokeo", BrokerName: "Spokeo", ResponseType: "pending",
		EmailSubject: "We got it", NeedsReview: true, ReceivedAt: now.AddDate(0, 0, -2)}
	if err := s.historyStore.AddBrokerResponse(ack); err != nil {
		t.Fatal(err)
	}

	page := checkGET(s, "/pipeline/responses/"+itoa(reply.ID)).Body.String()
	for _, want := range []string{"Accept: No data held", "Dismiss, keep status", "latest removal request moves to <strong>No data held</strong>", `action="/api/pipeline/responses/` + itoa(reply.ID) + `/accept"`} {
		if !strings.Contains(page, want) {
			t.Errorf("review page is missing %q", want)
		}
	}
	if sig, bad := bodyLooksLikeTemplateError(page); bad {
		t.Fatalf("template error %q", sig)
	}
	// An acknowledgement settles nothing: only Mark Reviewed.
	if page := checkGET(s, "/pipeline/responses/"+itoa(ack.ID)).Body.String(); strings.Contains(page, "Accept:") || !strings.Contains(page, "Mark Reviewed") {
		t.Error("an acknowledgement offers Accept")
	}

	rec := post(t, s, "/api/pipeline/responses/"+itoa(reply.ID)+"/accept", url.Values{})
	// Back to Action Required for the next one.
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/pipeline?view=actions" {
		t.Fatalf("accept: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	latest, _ := s.historyStore.LatestRequests("default")
	if len(latest) != 1 || latest[0].PipelineStatus != history.PipelineNoData {
		t.Errorf("after accept: %+v", latest)
	}
	if pipe := checkGET(s, "/pipeline").Body.String(); !strings.Contains(pipe, "No data held") {
		t.Error("the Pipeline doesn't show No data held")
	}
	// A reply already marked reviewed (before Accept existed) can still be applied.
	marked := &history.BrokerResponse{ProfileID: "default", BrokerID: "acme-eu", BrokerName: "Acme EU", ResponseType: "no_data_held",
		EmailSubject: "Nothing here", NeedsReview: false, ReceivedAt: now}
	if err := s.historyStore.AddBrokerResponse(marked); err != nil {
		t.Fatal(err)
	}
	if page := checkGET(s, "/pipeline/responses/"+itoa(marked.ID)).Body.String(); !strings.Contains(page, "Accept: No data held") || strings.Contains(page, "Dismiss") {
		t.Error("a reviewed reply should offer Accept and no Dismiss")
	}
	if rec := post(t, s, "/api/pipeline/responses/99999/accept", url.Values{}); rec.Code != http.StatusNotFound {
		t.Errorf("unknown reply: %d", rec.Code)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
