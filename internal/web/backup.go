package web

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/backup"
	"github.com/drumandbytes/delistd/internal/config"
)

// BackupEvery is how old the newest backup gets before the scheduled run
// makes another (with backup.weekly on).
const BackupEvery = 7 * 24 * time.Hour

// backupStaleAfter is when the dashboard starts saying the last backup is old.
const backupStaleAfter = 14 * 24 * time.Hour

// backupView is what the Settings "Backups" card shows.
type backupView struct {
	Folder      string
	HasPassword bool
	Weekly      bool
	Recent      []backup.Info
	FolderOK    bool // the folder (or the drive it's on) is there
	MinLen      int
	Message     string
	Success     bool
}

func (s *Server) backupView() backupView {
	v := backupView{MinLen: backup.MinPasswordLen}
	cfg := s.getConfig()
	if cfg == nil {
		return v
	}
	v.Folder, v.HasPassword, v.Weekly = cfg.Backup.Folder, cfg.Backup.Password != "", cfg.Backup.Weekly
	if v.Folder != "" {
		list, err := backup.List(v.Folder)
		v.FolderOK = err == nil && folderReachable(v.Folder)
		if len(list) > 5 {
			list = list[:5]
		}
		v.Recent = list
	}
	return v
}

// MakeBackup writes a backup to the configured folder and prunes old ones.
func (s *Server) MakeBackup(now time.Time) (string, error) {
	cfg := s.getConfig()
	if cfg == nil || !cfg.Backup.Ready() {
		return "", errors.New("choose a backup folder and a backup password first")
	}
	pass, err := config.Reveal(cfg.Backup.Password)
	if err != nil {
		return "", err
	}
	var snap backup.Snapshot
	if s.historyStore != nil {
		snap = s.historyStore.SnapshotTo
	}
	path, err := backup.Create(s.dataDir, cfg.Backup.Folder, pass, Version, snap, now)
	if err != nil {
		return "", err
	}
	_, _ = backup.Prune(cfg.Backup.Folder, cfg.Backup.Keep)
	return path, nil
}

// handleSettingsBackup handles the Backups card: save the folder, password
// and weekly switch, or back up now. Restoring is a terminal command, since
// it replaces the files this app has open.
func (s *Server) handleSettingsBackup(w http.ResponseWriter, r *http.Request) {
	limitFormBody(w, r)
	if err := r.ParseForm(); err != nil {
		s.renderBackupMessage(w, r, "Failed to parse form", false)
		return
	}
	cfg := s.getConfig()
	if cfg == nil {
		s.renderBackupMessage(w, r, "Finish setup first.", false)
		return
	}

	switch r.FormValue("action") {
	case "save":
		newCfg := *cfg
		newCfg.Backup.Folder = strings.TrimSpace(r.FormValue("folder"))
		newCfg.Backup.Weekly = r.FormValue("weekly") == "on"
		if f := newCfg.Backup.Folder; f != "" && !filepath.IsAbs(f) {
			s.renderBackupMessage(w, r, "The backup folder must be a full path, for example /media/you/Drive/Expunge backups.", false)
			return
		}
		pass, confirm := r.FormValue("password"), r.FormValue("password_confirm")
		changed := false
		if pass != "" || confirm != "" {
			if len(pass) < backup.MinPasswordLen {
				s.renderBackupMessage(w, r, fmt.Sprintf("The backup password must be at least %d characters.", backup.MinPasswordLen), false)
				return
			}
			if pass != confirm {
				s.renderBackupMessage(w, r, "The two passwords don't match.", false)
				return
			}
			newCfg.Backup.Password, changed = pass, true
		}
		if err := s.saveConfig(&newCfg); err != nil {
			s.renderBackupMessage(w, r, "Failed to save configuration: "+err.Error(), false)
			return
		}
		s.config.Store(&newCfg)
		msg := "Backup settings saved."
		if changed {
			msg += " Keep the backup password in your password manager: without it the backups can't be opened. Backups made before keep their old password."
		}
		if !newCfg.Backup.Ready() {
			msg += " Backups start once both a folder and a password are set."
		}
		s.renderBackupMessage(w, r, msg, true)

	case "now":
		path, err := s.MakeBackup(time.Now())
		if err != nil {
			s.renderBackupMessage(w, r, "No backup was made: "+err.Error(), false)
			return
		}
		s.renderBackupMessage(w, r, "Backup saved: "+path, true)

	default:
		s.renderBackupMessage(w, r, "Unknown action.", false)
	}
}

func (s *Server) renderBackupMessage(w http.ResponseWriter, r *http.Request, message string, success bool) {
	v := s.backupView()
	v.Message, v.Success = message, success
	s.renderSettings(w, r, map[string]interface{}{"Backup": v})
}

// backupNudge is the dashboard's line about backups once they are set up,
// or "" while they are recent. Before they are set up it says nothing: the
// Settings card offers them, and an unasked-for nag would never go away.
func backupNudge(cfg *config.Config, now time.Time) (text, action string) {
	if cfg == nil || !cfg.Backup.Ready() {
		return "", ""
	}
	if backup.Due(cfg.Backup.Folder, backupStaleAfter, now) {
		if !folderReachable(cfg.Backup.Folder) {
			return "No recent backup: the backup drive isn't connected", "See backups"
		}
		return "No backup in the last two weeks", "Back up"
	}
	return "", ""
}

// folderReachable reports whether folder, or the folder it would be created
// in, exists: false usually means an unplugged drive.
func folderReachable(folder string) bool {
	if _, err := os.Stat(folder); err == nil {
		return true
	}
	st, err := os.Stat(filepath.Dir(folder))
	return err == nil && st.IsDir()
}
