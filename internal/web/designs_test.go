package web

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
)

// The design setting: applied in the head before the page draws, with
// "current" (no value) as the default, and offered as one small radio group
// at the foot of Settings.
func TestDesignSettingIsAppliedBeforeFirstPaint(t *testing.T) {
	s := smokeServer(t)
	page := checkGET(s, "/").Body.String()
	head, _, ok := strings.Cut(page, "</head>")
	if !ok {
		t.Fatal("no </head>")
	}
	for _, want := range []string{"const DESIGN_KEY = 'expunge-design'", "['current', 'original', 'bolder', 'concept']",
		"root.toggleAttribute('data-moles', design !== 'current')", "applyDesign();"} {
		if !strings.Contains(head, want) {
			t.Errorf("the head doesn't apply the design before first paint: missing %q", want)
		}
	}
	// It sits in the theme's inline <script>, which renderWithCSRF gives the
	// CSP nonce (nonceScripts), so the browser runs it.
	if !regexp.MustCompile(`(?s)<script[^>]*>\s*const THEME_KEY[^<]*const DESIGN_KEY`).MatchString(head) {
		t.Error("the design code isn't in the theme's head script")
	}

	settings := checkGET(s, "/settings").Body.String()
	_, pick, ok := strings.Cut(settings, `<fieldset class="design-pick"`)
	if !ok {
		t.Fatal("Settings has no Design choice")
	}
	pick, _, _ = strings.Cut(pick, "</fieldset>")
	if !strings.Contains(pick, "<legend>Design</legend>") || !strings.Contains(pick, "not what they say") {
		t.Error("the Design choice has no legend or description")
	}
	for _, v := range []string{"current", "original", "bolder", "concept"} {
		if !strings.Contains(pick, `<input type="radio" name="design" value="`+v+`"`) {
			t.Errorf("Design choice is missing %s", v)
		}
	}
	if regexp.MustCompile(`\son[a-z]+=`).MatchString(pick) || strings.Contains(pick, "data-tab") {
		t.Error("the Design choice should use app.js (no inline handlers) and show on every Settings tab")
	}
	js, err := os.ReadFile("static/js/app.js")
	if err != nil || !strings.Contains(string(js), `e.target.matches('input[name="design"]')`) {
		t.Errorf("app.js doesn't apply a Design change: %v", err)
	}
}

// Current looks as it did: every moles.css rule is keyed on [data-moles]
// (set only for the three mole designs), and each picture the moles replace
// is still there for Current.
func TestCurrentDesignGetsNoMoles(t *testing.T) {
	css, err := os.ReadFile("static/css/moles.css")
	if err != nil {
		t.Fatal(err)
	}
	rule := regexp.MustCompile(`(?m)^\s*([^@/*}\s][^{]*)\{`)
	for _, m := range rule.FindAllStringSubmatch(stripComments(string(css)), -1) {
		for _, sel := range strings.Split(m[1], ",") {
			sel = strings.TrimSpace(sel)
			if !strings.HasPrefix(sel, "[data-moles] ") && !strings.HasPrefix(sel, ":root:not([data-moles]) ") {
				t.Errorf("moles.css rule applies to Current too: %q", sel)
			}
		}
	}
	for _, want := range []string{":root:not([data-moles]) .mole,", "[data-moles] .design-plain { display: none; }"} {
		if !strings.Contains(string(css), want) {
			t.Errorf("moles.css is missing %q", want)
		}
	}

	for _, f := range []string{"history.html", "tasks.html", "login.html", "partials/broker-empty.html", "setup/complete.html"} {
		b, err := os.ReadFile("templates/" + f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "design-plain") || !strings.Contains(string(b), "moles.svg#") {
			t.Errorf("%s should keep its plain picture for Current beside the mole", f)
		}
	}
}

// Accepting a confirmed reply from the list waits for the mole animation
// only in the mole designs: the template holds the delay aside, and app.js
// applies it on press unless the design is Current or motion is reduced.
func TestAcceptDelayOnlyInMoleDesigns(t *testing.T) {
	s := smokeServer(t)
	if err := s.historyStore.Add(&history.Record{ProfileID: "default", BrokerID: "spokeo", BrokerName: "Spokeo", Email: "e", Template: "gdpr", Status: history.StatusSent, SentAt: time.Now().Add(-48 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	r := addReply(t, s, "success", "Opt-out completed", "We have removed your data.", true)
	body := pipelineGET(s, "/pipeline?view=actions", true).Body.String()
	accept := fmt.Sprintf(`hx-post="/api/pipeline/responses/%d/accept" hx-target="closest article" hx-swap="outerHTML" data-mole-swap="outerHTML swap:1200ms"`, r.ID)
	if !strings.Contains(body, accept) {
		t.Errorf("the Accept button should swap at once, with the mole delay held aside:\n%s", body)
	}
	if strings.Contains(body, `hx-swap="outerHTML swap:`) {
		t.Error("a swap delay is set for every design")
	}
	js, _ := os.ReadFile("static/js/app.js")
	for _, want := range []string{"hasAttribute('data-moles') && !calm.matches", "}, true);"} {
		if !strings.Contains(string(js), want) {
			t.Errorf("app.js doesn't gate the Accept delay: missing %q", want)
		}
	}
}

func stripComments(css string) string {
	return regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(css, "")
}

// Bolder: every bolder.css rule is keyed on the Bolder design, and its own
// pieces stay hidden in the other three.
func TestBolderStylesOnlyApplyToBolder(t *testing.T) {
	css, err := os.ReadFile("static/css/bolder.css")
	if err != nil {
		t.Fatal(err)
	}
	rule := regexp.MustCompile(`(?m)^\s*([^@/*}\s][^{]*)\{`)
	for _, m := range rule.FindAllStringSubmatch(stripComments(string(css)), -1) {
		for _, sel := range strings.Split(m[1], ",") {
			sel = strings.TrimSpace(sel)
			if strings.HasPrefix(sel, "50%") || strings.HasPrefix(sel, "25%") || strings.HasPrefix(sel, "75%") {
				continue // keyframe steps
			}
			if !strings.HasPrefix(sel, `[data-design="bolder"]`) && !strings.HasPrefix(sel, `:root:not([data-design="bolder"]) `) {
				t.Errorf("bolder.css rule applies outside Bolder: %q", sel)
			}
		}
	}
	if !strings.Contains(string(css), `:root:not([data-design="bolder"]) .design-bolder { display: none; }`) {
		t.Error("Bolder-only pieces aren't hidden in the other designs")
	}
	page := checkGET(smokeServer(t), "/").Body.String()
	for _, want := range []string{`href="/static/css/bolder.css"`, `src="/static/js/bolder.js" defer`} {
		if !strings.Contains(page, want) {
			t.Errorf("the layout doesn't load %s", want)
		}
	}
}

// The banner's words come from the real counts, and it says nothing needs
// you only when What's next is empty.
func TestBolderBannerSaysWhatIsTrue(t *testing.T) {
	cases := []struct {
		st                    PipelineStats
		steps                 int
		headline, line, notIn string
	}{
		{PipelineStats{}, 0, "No brokers written to yet", "Nothing needs you.", ""},
		{PipelineStats{Confirmed: 1, AwaitingResponse: 2, CheckSent: 1}, 0, "1 broker dealt with, 3 still to answer", "Nothing needs you.", ""},
		{PipelineStats{Confirmed: 4, NoData: 5, CheckNotFound: 1, EmailSent: 31}, 2, "10 brokers dealt with, 31 still to answer", "What's next, above, has something for you.", "Nothing needs you"},
	}
	for _, c := range cases {
		b := newBolderBanner(c.st, c.steps)
		if b.Headline != c.headline || !strings.HasSuffix(b.Line, c.line) || (c.notIn != "" && strings.Contains(b.Line, c.notIn)) {
			t.Errorf("newBolderBanner(%+v, %d) = %+v", c.st, c.steps, b)
		}
	}

	page := checkGET(smokeServer(t), "/").Body.String()
	_, banner, ok := strings.Cut(page, `<div class="night design-bolder mb-8" data-bonk>`)
	if !ok {
		t.Fatal("the Dashboard has no Bolder banner")
	}
	banner, _, _ = strings.Cut(banner, `class="figures`)
	for _, want := range []string{"No brokers written to yet", "Whacking is just for fun. Expunge does the real deleting.", `aria-label="Whack the email mole"`, `type="button"`} {
		if !strings.Contains(banner, want) {
			t.Errorf("the banner is missing %q", want)
		}
	}
	if strings.Contains(banner, "<h") || strings.Contains(banner, "hx-") || strings.Contains(banner, "<form") {
		t.Error("the banner should add no headings and no requests")
	}
}

// The game and the Accept effect are decoration: bolder.js makes no
// requests, acts only in Bolder, keeps still under reduced motion, and the
// Accept effect waits for the server's yes.
func TestBolderScriptIsOnlyDecoration(t *testing.T) {
	b, err := os.ReadFile("static/js/bolder.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	for _, bad := range []string{"fetch(", "htmx.ajax", "XMLHttpRequest", ".submit(", "hx-post", "sendBeacon"} {
		if strings.Contains(js, bad) {
			t.Errorf("bolder.js should make no requests: has %q", bad)
		}
	}
	for _, want := range []string{"root.dataset.design === 'bolder'", "prefers-reduced-motion: reduce", "e.detail.successful", "document.hidden", "IntersectionObserver"} {
		if !strings.Contains(js, want) {
			t.Errorf("bolder.js is missing %q", want)
		}
	}
	for _, f := range []string{"login.html", "error.html"} {
		page, _ := os.ReadFile("templates/" + f)
		if !strings.Contains(string(page), "card night-card") {
			t.Errorf("%s has no night-card hook", f)
		}
	}
	brokers, _ := os.ReadFile("templates/brokers.html")
	if !strings.Contains(string(brokers), `id="mole-dig" class="night dig design-bolder" aria-hidden="true"`) {
		t.Error("the sending card has no Bolder tunnel")
	}
}

// Mole concept: every concept.css rule is keyed on that design, its pieces
// stay hidden elsewhere, it has its own drawing for every mole, and the font
// ships with its licence.
func TestConceptStylesOnlyApplyToConcept(t *testing.T) {
	css, err := os.ReadFile("static/css/concept.css")
	if err != nil {
		t.Fatal(err)
	}
	// Selectors are the text before each "{", after the last "}" or at-rule.
	for _, chunk := range strings.Split(stripComments(string(css)), "{") {
		sels := chunk[strings.LastIndex(chunk, "}")+1:]
		sels = strings.TrimSpace(sels)
		if sels == "" || strings.HasPrefix(sels, "@") || strings.HasPrefix(sels, "40%") {
			continue // at-rules and the keyframe step
		}
		for _, sel := range strings.Split(sels, ",") {
			sel = strings.TrimSpace(sel)
			if !strings.HasPrefix(sel, `[data-design="concept"] `) && sel != `:root[data-design="concept"]` &&
				!strings.HasPrefix(sel, `:root:not([data-design="concept"]) `) {
				t.Errorf("concept.css rule applies outside Mole concept: %q", sel)
			}
		}
	}
	own, err := os.ReadFile("static/img/concept-moles.svg")
	if err != nil {
		t.Fatal(err)
	}
	lilac, _ := os.ReadFile("static/img/moles.svg")
	for _, m := range regexp.MustCompile(`<symbol id="(m-[a-z-]+)"`).FindAllStringSubmatch(string(lilac), -1) {
		if !strings.Contains(string(own), `<symbol id="`+m[1]+`"`) {
			t.Errorf("concept-moles.svg has no %s", m[1])
		}
	}
	for _, f := range []string{"bagel-fat-one-latin-400-normal.woff2", "bagel-fat-one-latin-ext-400-normal.woff2", "bagel-fat-one-LICENSE.txt"} {
		if _, err := os.Stat("static/fonts/" + f); err != nil {
			t.Error(err)
		}
	}
	if strings.Contains(string(css), "http") {
		t.Error("concept.css should load nothing from outside the app")
	}
}

// The lawn game is a toy: it says so, its markup and script make no
// requests, and the one palette leaves the stored theme alone.
func TestConceptLawnIsOnlyDecoration(t *testing.T) {
	page := checkGET(smokeServer(t), "/").Body.String()
	_, lawn, ok := strings.Cut(page, `<div class="lawnhost design-concept" data-lawn>`)
	if !ok {
		t.Fatal("the Dashboard has no lawn")
	}
	lawn, _, _ = strings.Cut(lawn, "data-bonk")
	for _, want := range []string{"Just a game: the moles and the button send and delete nothing.", "Let Expunge do it", "or whack them yourself", `aria-label="Hole 1, email is up"`} {
		if !strings.Contains(lawn, want) {
			t.Errorf("the lawn is missing %q", want)
		}
	}
	for _, bad := range []string{"<h2", "<form", "hx-", "<a ", "bonk them"} {
		if strings.Contains(lawn, bad) {
			t.Errorf("the lawn should add no headings, links or requests: has %q", bad)
		}
	}
	b, err := os.ReadFile("static/js/concept.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	for _, bad := range []string{"fetch(", "htmx.ajax", "XMLHttpRequest", ".submit(", "hx-post", "sendBeacon", "localStorage"} {
		if strings.Contains(js, bad) {
			t.Errorf("concept.js should only decorate: has %q", bad)
		}
	}
	for _, want := range []string{"root.dataset.design === 'concept'", "prefers-reduced-motion: reduce", "document.hidden", "IntersectionObserver"} {
		if !strings.Contains(js, want) {
			t.Errorf("concept.js is missing %q", want)
		}
	}
	head, _, _ := strings.Cut(page, "</head>")
	if !strings.Contains(head, "onePalette || mode === 'dark'") || strings.Count(head, "localStorage.removeItem(THEME_KEY)") != 1 {
		t.Error("Mole concept should override the palette without touching the stored theme")
	}
}

// Rows for the four things you do by hand get their own mole; the rest keep
// their status colour's, and every name has a drawing in both sets.
func TestRowMolesSayWhatToDo(t *testing.T) {
	for kind, want := range map[string]string{"captcha": "captcha", "manual_form": "form", "form_required": "form",
		"confirm": "confirm", "confirmation_required": "confirm", "review": "review",
		"check_needs_you": "warning", "success": "success", "rejected": "error", "email_sent": "neutral"} {
		if got := moleFor(kind); got != want {
			t.Errorf("moleFor(%q) = %q, want %q", kind, got, want)
		}
		for _, f := range []string{"static/img/moles.svg", "static/img/concept-moles.svg"} {
			b, err := os.ReadFile(f)
			if err != nil || strings.Count(string(b), `<symbol id="m-`+want+`"`) != 1 {
				t.Errorf("%s should have one m-%s: %v", f, want, err)
			}
		}
	}
}

// What needs you comes first: both scenes sit below What's next.
func TestScenesSitBelowWhatsNext(t *testing.T) {
	page := checkGET(smokeServer(t), "/").Body.String()
	next := strings.Index(page, `id="next-steps-title"`)
	for _, scene := range []string{"data-lawn", "data-bonk"} {
		if at := strings.Index(page, scene); next < 0 || at < next {
			t.Errorf("%s should come after What's next", scene)
		}
	}
}
