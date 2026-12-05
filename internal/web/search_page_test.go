package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/smtptest"
)

// searchServer has two people-search sites (one with a web form only) and a
// marketing broker.
func searchServer(t *testing.T) (*Server, *smtptest.Relay) {
	t.Helper()
	relay := smtptest.Start(t)
	s := sendServer(t, relay)
	s.brokers().Brokers = []broker.Broker{
		{ID: "peeps", Name: "Peeps", Email: "privacy@peeps.example", Website: "https://www.peeps.example", OptOutURL: "https://www.peeps.example/optout", Region: "us", Category: "people-search"},
		{ID: "formsite", Name: "Form Site", Website: "https://formsite.example", OptOutURL: "https://formsite.example/remove", Region: "us", Category: "people-search"},
		{ID: "mkt", Name: "Marketing Co", Email: "privacy@mkt.example", Website: "https://mkt.example", Region: "us", Category: "marketing"},
	}
	return s, relay
}

func TestSearchPageListsOnlyPeopleSearchSites(t *testing.T) {
	s, _ := searchServer(t)
	rec := checkGET(s, "/pipeline/search")
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	if sig, bad := bodyLooksLikeTemplateError(body); bad {
		t.Fatalf("template error %q", sig)
	}
	for _, want := range []string{`id="site-peeps"`, `id="site-formsite"`, `href="https://www.peeps.example"`, "Not searched yet", `action="/api/search/peeps"`, "No email on file"} {
		if !strings.Contains(body, want) {
			t.Errorf("page is missing %q", want)
		}
	}
	if strings.Contains(body, "site-mkt") {
		t.Error("page lists a marketing broker")
	}
}

func TestSearchRecordFoundMovesToReadyAndShowsOnAdvance(t *testing.T) {
	s, relay := searchServer(t)
	rec := post(t, s, "/api/search/peeps", url.Values{"result": {"found"}, "listing_url": {"https://www.peeps.example/p/1"}})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "site=peeps&saved=1") {
		t.Fatalf("record: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := post(t, s, "/api/search/formsite", url.Values{"result": {"found"}, "listing_url": {"https://formsite.example/p/2"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("record formsite: %d", rec.Code)
	}
	ready, err := s.historyStore.ReadyForRemoval("default")
	if err != nil || len(ready) != 2 {
		t.Fatalf("ReadyForRemoval = %v, %v", ready, err)
	}
	if len(relay.Recipients()) != 0 {
		t.Fatal("recording a search sent mail")
	}

	page := checkGET(s, "/pipeline/search?site=peeps&saved=1").Body.String()
	for _, want := range []string{"Recorded.", "Found ", "https://www.peeps.example/p/1"} {
		if !strings.Contains(page, want) {
			t.Errorf("search page is missing %q", want)
		}
	}

	// The Send removal page: a checkbox for the site with an email, its web
	// form and Mark sent for the one without.
	adv := checkGET(s, "/pipeline/advance").Body.String()
	if sig, bad := bodyLooksLikeTemplateError(adv); bad {
		t.Fatalf("advance template error %q", sig)
	}
	for _, want := range []string{`id="advance-peeps"`, "Your search found:", `href="https://formsite.example/remove"`, `hx-post="/api/brokers/formsite/mark-sent"`} {
		if !strings.Contains(adv, want) {
			t.Errorf("advance page is missing %q", want)
		}
	}
	if strings.Contains(adv, `id="advance-formsite"`) {
		t.Error("the form-only site has a send checkbox")
	}

	// Action Required points the form-only site at its form.
	pipe := checkGET(s, "/pipeline").Body.String()
	for _, want := range []string{"Your search found it lists you. Review its removal letter", "It removes listings through its web form only"} {
		if !strings.Contains(pipe, want) {
			t.Errorf("Action Required is missing %q", want)
		}
	}
}

func TestSearchRecordRefusesBadInput(t *testing.T) {
	s, _ := searchServer(t)
	for name, c := range map[string]struct {
		path string
		form url.Values
		want string
	}{
		"no result":         {"/api/search/peeps", url.Values{}, "choose what the search showed"},
		"bad result":        {"/api/search/peeps", url.Values{"result": {"no_data_held"}}, "choose what the search showed"},
		"found, no link":    {"/api/search/peeps", url.Values{"result": {"found"}}, "give the link"},
		"another site":      {"/api/search/peeps", url.Values{"result": {"found"}, "listing_url": {"https://evil.example/x"}}, "not on Peeps's site (peeps.example)"},
		"not a search site": {"/api/search/mkt", url.Values{"result": {"not_found"}}, "isn't a people-search site"},
	} {
		rec := post(t, s, c.path, c.form)
		loc, _ := url.QueryUnescape(rec.Header().Get("Location"))
		if rec.Code != http.StatusSeeOther || !strings.Contains(loc, c.want) {
			t.Errorf("%s: %d %q, want an error mentioning %q", name, rec.Code, loc, c.want)
		}
	}
	// The message is shown in that site's own card.
	page := checkGET(s, "/pipeline/search?site=peeps&error=Not+recorded%3A+nope").Body.String()
	if i, j := strings.Index(page, `id="site-peeps"`), strings.Index(page, "Not recorded: nope"); i < 0 || j < i || j > strings.Index(page, `id="site-formsite"`) {
		t.Error("the error isn't shown inside the site's card")
	}
	if rec := post(t, s, "/api/search/nobody", url.Values{"result": {"blocked"}}); rec.Code != http.StatusNotFound {
		t.Errorf("unknown broker: %d", rec.Code)
	}
	all, err := s.historyStore.GetAllRequests("default")
	if err != nil || len(all) != 0 {
		t.Errorf("refused input still recorded %d rows (%v)", len(all), err)
	}
}

func TestSearchRecordBlockedIsNeedsYou(t *testing.T) {
	s, _ := searchServer(t)
	if rec := post(t, s, "/api/search/peeps", url.Values{"result": {"blocked"}, "listing_url": {"https://www.peeps.example/ignored"}}); rec.Code != http.StatusSeeOther {
		t.Fatalf("record: %d", rec.Code)
	}
	latest, err := s.historyStore.LatestRequests("default")
	if err != nil || len(latest) != 1 {
		t.Fatalf("LatestRequests = %v, %v", latest, err)
	}
	if latest[0].PipelineStatus != history.PipelineCheckNeedsYou || latest[0].ListingURL != "" {
		t.Errorf("blocked row = %q, listing %q", latest[0].PipelineStatus, latest[0].ListingURL)
	}
	if body := checkGET(s, "/pipeline").Body.String(); !strings.Contains(body, "Your search of its site was blocked") {
		t.Error("Action Required doesn't explain the blocked search")
	}
}
