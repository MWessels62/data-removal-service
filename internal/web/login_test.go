package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/config"
)

const loginPass = "a long enough passphrase"

var realWebDetails = []string{"Realfirst", "Secretlast", "real.me@example.org", "42 Hidden Road", "1985-05-05"}

// loginServer serves a config saved to a real file, with one plain test profile.
func loginServer(t *testing.T) *Server {
	t.Helper()
	t.Cleanup(config.LockAllProfiles)
	saved := loginLimiter
	loginLimiter = NewRateLimiter(5, time.Minute)
	t.Cleanup(func() { loginLimiter = saved })
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := config.Save(path, testConfig()); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t, cfg)
	s.configPath = path
	return s
}

func postWithCookie(t *testing.T, s *Server, target string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := loopbackRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	s.setupRouter().ServeHTTP(rec, req)
	return rec
}

func getWithCookie(s *Server, target string, cookie *http.Cookie) string {
	req := loopbackRequest(http.MethodGet, target, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	s.setupRouter().ServeHTTP(rec, req)
	return rec.Body.String()
}

func profileCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == activeProfileCookie {
			return c
		}
	}
	return nil
}

func addSealedProfile(t *testing.T, s *Server) (*http.Cookie, string) {
	t.Helper()
	rec := post(t, s, "/settings/profiles/new", url.Values{
		"first_name": {"Realfirst"}, "last_name": {"Secretlast"}, "email": {"real.me@example.org"},
		"address": {"42 Hidden Road"}, "date_of_birth": {"1985-05-05"},
		"seal": {"1"}, "seal_passphrase": {loginPass}, "seal_confirm": {loginPass},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("add profile: %d %s", rec.Code, rec.Body.String())
	}
	c := profileCookie(rec)
	if c == nil {
		t.Fatal("adding an encrypted profile didn't make it active")
	}
	return c, c.Value
}

func TestWebEncryptedProfileLoginLogout(t *testing.T) {
	s := loginServer(t)
	cookie, id := addSealedProfile(t, s)

	raw, _ := os.ReadFile(s.configPath)
	for _, v := range realWebDetails {
		if strings.Contains(string(raw), v) {
			t.Errorf("config.yaml contains %q", v)
		}
	}
	// Logged in straight after adding it: it's active, with a Log out button.
	page := getWithCookie(s, "/settings", cookie)
	for _, want := range []string{"Realfirst", "🔒 Encrypted", `action="/logout"`} {
		if !strings.Contains(page, want) {
			t.Errorf("settings while logged in is missing %q", want)
		}
	}

	// Log out: the details leave memory and the test profile is active.
	rec := postWithCookie(t, s, "/logout", url.Values{}, cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("logout: %d", rec.Code)
	}
	cookie = profileCookie(rec)
	if !s.getConfig().IsLocked(id) {
		t.Fatal("still unlocked after logging out")
	}
	page = getWithCookie(s, "/settings", cookie)
	if strings.Contains(page, "Realfirst") || !strings.Contains(page, "Encrypted profile") || !strings.Contains(page, `href="/login"`) {
		t.Errorf("settings after logout:\n%s", page)
	}
	if !strings.Contains(page, "🔒 "+id+" (log in)") {
		t.Error("the switcher doesn't offer the locked profile")
	}

	// Choosing it in the switcher goes to the login page.
	rec = postWithCookie(t, s, "/api/profile", url.Values{"profile_id": {id}, "redirect": {"/pipeline"}}, cookie)
	if loc := rec.Header().Get("Location"); !strings.HasPrefix(loc, "/login?profile="+id) {
		t.Errorf("switching to a locked profile went to %q", loc)
	}
	if body := getWithCookie(s, "/login?profile="+id, cookie); !strings.Contains(body, `type="password"`) || !strings.Contains(body, "Log in to a profile") {
		t.Error("login page didn't render")
	}

	// A wrong passphrase is refused; the right one logs in.
	rec = postWithCookie(t, s, "/login", url.Values{"profile_id": {id}, "passphrase": {"not it at all"}}, cookie)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Wrong passphrase.") {
		t.Errorf("wrong passphrase: %d", rec.Code)
	}
	rec = postWithCookie(t, s, "/login", url.Values{"profile_id": {id}, "passphrase": {loginPass}, "redirect": {"/settings"}}, cookie)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/settings" || profileCookie(rec).Value != id {
		t.Fatalf("login: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if page := getWithCookie(s, "/settings", profileCookie(rec)); !strings.Contains(page, "Realfirst") {
		t.Error("logged-in profile isn't shown")
	}
	// The redirect after login stays on this site.
	if got := safeRedirect("//evil.example/x"); got != "/" {
		t.Errorf("safeRedirect = %q", got)
	}
}

func TestWebLoginIsRateLimited(t *testing.T) {
	s := loginServer(t)
	_, id := addSealedProfile(t, s)
	postWithCookie(t, s, "/logout", url.Values{}, nil)
	var last *httptest.ResponseRecorder
	for i := 0; i < 6; i++ {
		last = postWithCookie(t, s, "/login", url.Values{"profile_id": {id}, "passphrase": {"guess number one"}}, nil)
	}
	if last.Code != http.StatusTooManyRequests {
		t.Errorf("sixth try in a minute: %d", last.Code)
	}
	// Even the right passphrase waits now.
	if rec := postWithCookie(t, s, "/login", url.Values{"profile_id": {id}, "passphrase": {loginPass}}, nil); rec.Code != http.StatusTooManyRequests {
		t.Errorf("right passphrase while limited: %d", rec.Code)
	}
}

func TestWebNewProfilePassphraseChecks(t *testing.T) {
	s := loginServer(t)
	for name, form := range map[string]url.Values{
		"short":    {"seal": {"1"}, "seal_passphrase": {"short"}, "seal_confirm": {"short"}},
		"mismatch": {"seal": {"1"}, "seal_passphrase": {loginPass}, "seal_confirm": {loginPass + "x"}},
	} {
		form.Set("first_name", "Realfirst")
		form.Set("last_name", "Secretlast")
		form.Set("email", "real.me@example.org")
		rec := post(t, s, "/settings/profiles/new", form)
		if rec.Code == http.StatusSeeOther {
			t.Errorf("%s: saved anyway", name)
		}
		raw, _ := os.ReadFile(s.configPath)
		if strings.Contains(string(raw), "Realfirst") {
			t.Errorf("%s: wrote the details", name)
		}
	}
}

// With only locked profiles, every page asks you to log in (not first-run setup).
func TestWebOnlyLockedProfilesGoToLogin(t *testing.T) {
	s := loginServer(t)
	_, id := addSealedProfile(t, s)
	cfg, _ := config.Load(s.configPath)
	// Drop the test profile, keeping the encrypted one.
	keep := cfg.GetProfiles()[:0]
	for _, p := range cfg.GetProfiles() {
		if p.ID == id {
			keep = append(keep, p)
		}
	}
	cfg.Profiles = keep
	if err := config.Save(s.configPath, cfg); err != nil {
		t.Fatal(err)
	}
	postWithCookie(t, s, "/logout", url.Values{}, nil)
	rec := httptest.NewRecorder()
	s.setupRouter().ServeHTTP(rec, loopbackRequest(http.MethodGet, "/pipeline", nil))
	if rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
		t.Errorf("GET /pipeline with only a locked profile: %d %s", rec.Code, rec.Header().Get("Location"))
	}
}

func TestIdleLogout(t *testing.T) {
	s := loginServer(t)
	cookie, id := addSealedProfile(t, s) // logged in, which counts as activity
	now := time.Now()

	if s.lockIfIdle(now.Add(29 * time.Minute)) {
		t.Fatal("logged out before 30 idle minutes")
	}
	// Job-status polling by an open tab isn't activity...
	getWithCookie(s, "/api/job/active", cookie)
	if !s.lockIfIdle(time.Now().Add(31 * time.Minute)) {
		t.Fatal("not logged out after 31 idle minutes")
	}
	if !s.getConfig().IsLocked(id) {
		t.Fatal("idle logout left the profile unlocked")
	}

	// ...but using a page is, and the setting changes the window.
	rec := postWithCookie(t, s, "/login", url.Values{"profile_id": {id}, "passphrase": {loginPass}}, cookie)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("login: %d", rec.Code)
	}
	cfg := *s.getConfig()
	cfg.Options.LoginIdleMinutes = 5
	s.config.Store(&cfg)
	getWithCookie(s, "/settings", cookie)
	if s.lockIfIdle(time.Now().Add(4 * time.Minute)) {
		t.Error("logged out inside a 5-minute window")
	}
	if !s.lockIfIdle(time.Now().Add(6 * time.Minute)) {
		t.Error("not logged out after a 5-minute window")
	}
}

func TestWebLoginRememberAndForget(t *testing.T) {
	s := loginServer(t)
	_, id := addSealedProfile(t, s)
	t.Cleanup(func() { _ = config.ForgetProfile(id) })
	postWithCookie(t, s, "/logout", url.Values{}, nil)
	if body := getWithCookie(s, "/login", nil); !strings.Contains(body, `name="remember"`) {
		t.Error("the login page has no Remember option")
	}
	rec := postWithCookie(t, s, "/login", url.Values{"profile_id": {id}, "passphrase": {loginPass}, "remember": {"1"}}, nil)
	if rec.Code != http.StatusSeeOther || !config.IsRemembered(id) {
		t.Fatalf("login with remember: %d remembered %v", rec.Code, config.IsRemembered(id))
	}
	page := getWithCookie(s, "/settings", profileCookie(rec))
	if !strings.Contains(page, "Remembered") || !strings.Contains(page, `/settings/profiles/`+id+`/forget`) {
		t.Error("settings doesn't show it remembered")
	}
	if rec := postWithCookie(t, s, "/settings/profiles/"+id+"/forget", url.Values{}, profileCookie(rec)); rec.Code != http.StatusSeeOther || config.IsRemembered(id) {
		t.Errorf("forget: %d remembered %v", rec.Code, config.IsRemembered(id))
	}
}
