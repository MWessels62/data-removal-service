package web

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/go-chi/chi/v5"
)

// Encrypted ("sealed") profiles: logging in unlocks one in this server process
// (its key is kept in memory; see config/sealed.go) and makes it the active
// profile; logging out wipes every unlocked key and drops the opened details.
// A locked profile is invisible to every other page and job.

// loginLimiter slows down passphrase guessing: a few tries a minute.
var loginLimiter = NewRateLimiter(5, time.Minute)

// safeRedirect keeps a redirect on this site.
func safeRedirect(target string) string {
	if target == "" || !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") || strings.HasPrefix(target, "/login") {
		return "/"
	}
	return target
}

func setActiveProfileCookie(w http.ResponseWriter, id string) {
	http.SetCookie(w, &http.Cookie{Name: activeProfileCookie, Value: id, Path: "/", SameSite: http.SameSiteLaxMode, MaxAge: 365 * 24 * 60 * 60})
}

// hasOpenSealed reports whether an encrypted profile is unlocked right now.
func hasOpenSealed(cfg *config.Config) bool {
	if cfg == nil {
		return false
	}
	for _, p := range cfg.GetProfiles() {
		if p.Sealed != "" {
			return true
		}
	}
	return false
}

func (s *Server) renderLogin(w http.ResponseWriter, r *http.Request, profile, redirect, errMsg string) {
	var locked []string
	if cfg := s.getConfig(); cfg != nil {
		locked = cfg.LockedProfileIDs()
	}
	if profile == "" && len(locked) > 0 {
		profile = locked[0]
	}
	s.renderWithCSRF(w, r, "login.html", map[string]interface{}{
		"Title": "Log in", "Locked": locked, "Selected": profile, "Redirect": redirect, "Error": errMsg,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	cfg := s.getConfig()
	if r.Method == http.MethodGet {
		if cfg == nil || len(cfg.LockedProfileIDs()) == 0 {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		s.renderLogin(w, r, r.URL.Query().Get("profile"), safeRedirect(r.URL.Query().Get("redirect")), "")
		return
	}
	limitFormBody(w, r)
	if err := r.ParseForm(); err != nil {
		s.renderLogin(w, r, "", "/", "Could not read the form.")
		return
	}
	id, redirect := r.PostForm.Get("profile_id"), safeRedirect(r.PostForm.Get("redirect"))
	if !loginLimiter.Allow("login") {
		w.WriteHeader(http.StatusTooManyRequests)
		s.renderLogin(w, r, id, redirect, "Too many attempts. Wait a minute and try again.")
		return
	}
	if cfg == nil || !cfg.IsLocked(id) {
		if cfg != nil && cfg.IsSealed(id) { // already logged in
			setActiveProfileCookie(w, id)
			http.Redirect(w, r, redirect, http.StatusSeeOther)
			return
		}
		s.renderLogin(w, r, "", redirect, "Choose a profile to log in to.")
		return
	}
	newCfg := *cfg
	if err := newCfg.UnlockProfile(id, r.PostForm.Get("passphrase")); err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		msg := "Could not open the profile: " + err.Error()
		if errors.Is(err, config.ErrWrongProfilePassphrase) {
			msg = "Wrong passphrase."
		}
		s.renderLogin(w, r, id, redirect, msg)
		return
	}
	s.config.Store(&newCfg)
	if r.PostForm.Get("remember") == "1" {
		if err := newCfg.RememberProfile(id); err != nil {
			log.Printf("remember profile: %v", err) // logged in anyway; Settings shows it isn't remembered
		}
	}
	setActiveProfileCookie(w, id)
	http.Redirect(w, r, redirect, http.StatusSeeOther)
}

// handleForgetProfile removes an encrypted profile's key from the login
// keyring: the web side of 'delistd profile forget'.
func (s *Server) handleForgetProfile(w http.ResponseWriter, r *http.Request) {
	if err := config.ForgetProfile(chi.URLParam(r, "profileID")); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

// handleLogout locks every encrypted profile again: the keys are wiped and the
// config is read back from disk, so the opened details leave memory.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.lockAll()
	if cfg := s.getConfig(); cfg != nil {
		setActiveProfileCookie(w, cfg.PrimaryProfile().ID)
	}
	http.Redirect(w, r, "/?logged_out=1", http.StatusSeeOther)
}

// markActivity notes a person using the UI. The job-status polling a page
// does on its own, and static files, don't count: an open tab mustn't keep a
// profile unlocked.
func (s *Server) markActivity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Background polls (send progress, reply notifications) are not someone
		// using the page, so they don't hold off the idle logout.
		if !strings.HasPrefix(r.URL.Path, "/static/") && !strings.HasPrefix(r.URL.Path, "/api/job/") && r.URL.Path != "/api/notifications" {
			s.lastActivity.Store(time.Now().UnixNano())
		}
		next.ServeHTTP(w, r)
	})
}

// lockIfIdle logs out of every encrypted profile once nobody has used the UI
// for options.login_idle_minutes. It reports whether it did.
func (s *Server) lockIfIdle(now time.Time) bool {
	cfg := s.getConfig()
	if !hasOpenSealed(cfg) {
		return false
	}
	last := time.Unix(0, s.lastActivity.Load())
	if now.Sub(last) < cfg.Options.LoginIdle() {
		return false
	}
	s.lockAll()
	return true
}

// lockAll wipes every unlocked profile key and reads the config back from
// disk, so opened details leave memory.
func (s *Server) lockAll() {
	config.LockAllProfiles()
	if s.configPath == "" {
		return
	}
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	if cfg, err := config.Load(s.configPath); err == nil {
		s.config.Store(cfg)
		s.cfgStamp = fileStamp(s.configPath)
	}
}

func (s *Server) runIdleLogout(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			s.lockIfIdle(now)
		}
	}
}

// requireLogin sends every page to the login page when the only profiles are
// locked ones, instead of to first-run setup.
func (s *Server) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := s.getConfig()
		if cfg == nil || len(cfg.Profiles) > 0 || len(cfg.LockedProfileIDs()) == 0 ||
			r.URL.Path == "/login" || r.URL.Path == "/unlock" || strings.HasPrefix(r.URL.Path, "/static/") {
			next.ServeHTTP(w, r)
			return
		}
		http.Redirect(w, r, "/login?redirect="+url.QueryEscape(r.URL.Path), http.StatusSeeOther)
	})
}
