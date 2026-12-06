package web

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/config"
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
	setActiveProfileCookie(w, id)
	http.Redirect(w, r, redirect, http.StatusSeeOther)
}

// handleLogout locks every encrypted profile again: the keys are wiped and the
// config is read back from disk, so the opened details leave memory.
func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	config.LockAllProfiles()
	if s.configPath != "" {
		s.reloadMu.Lock()
		if cfg, err := config.Load(s.configPath); err == nil {
			s.config.Store(cfg)
			s.cfgStamp = fileStamp(s.configPath)
		}
		s.reloadMu.Unlock()
	}
	if cfg := s.getConfig(); cfg != nil {
		setActiveProfileCookie(w, cfg.PrimaryProfile().ID)
	}
	http.Redirect(w, r, "/?logged_out=1", http.StatusSeeOther)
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
