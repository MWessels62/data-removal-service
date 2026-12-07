package web

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/backup"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/smtptest"
)

func TestBackupSettings(t *testing.T) {
	s := smokeServer(t)
	s.dataDir = filepath.Dir(s.configPath)
	folder := filepath.Join(t.TempDir(), "Expunge backups")

	q := url.Values{"action": {"save"}, "folder": {folder}, "password": {"long enough pass"}, "password_confirm": {"different pass!"}}
	if rec := do(t, s, http.MethodPost, "/settings/backup?"+q.Encode(), false); !strings.Contains(rec.Body.String(), "don&#39;t match") {
		t.Fatal("mismatched passwords accepted")
	}
	q.Set("password_confirm", "long enough pass")
	q.Set("weekly", "on")
	rec := do(t, s, http.MethodPost, "/settings/backup?"+q.Encode(), false)
	if !strings.Contains(rec.Body.String(), "Backup settings saved") || !s.getConfig().Backup.Ready() || !s.getConfig().Backup.Weekly {
		t.Fatalf("save: %d", rec.Code)
	}
	saved, _ := os.ReadFile(s.configPath)
	if strings.Contains(string(saved), "long enough pass") {
		t.Error("backup password stored in the clear")
	}
	reloaded, err := config.Load(s.configPath)
	if err != nil || reloaded.Backup.Password != "long enough pass" || reloaded.Backup.Folder != folder {
		t.Errorf("reloaded backup settings: %+v %v", reloaded.Backup, err)
	}

	rec = do(t, s, http.MethodPost, "/settings/backup?action=now", false)
	if !strings.Contains(rec.Body.String(), "Backup saved") {
		t.Fatalf("back up now: %s", rec.Body.String())
	}
	list, _ := backup.List(folder)
	if len(list) != 1 {
		t.Fatalf("backups: %v", list)
	}
	c, err := backup.Read(list[0].Path, "long enough pass")
	if err != nil || len(c.Files["history.db"]) == 0 || len(c.Files["config.yaml"]) == 0 {
		t.Fatalf("backup contents: %v", err)
	}
	if page := checkGET(s, "/settings").Body.String(); !strings.Contains(page, list[0].Name) || !strings.Contains(page, `id="backup"`) {
		t.Error("settings doesn't list the backup")
	}
	if text, _ := backupNudge(s.getConfig(), time.Now()); text != "" {
		t.Errorf("fresh backup still nudged: %q", text)
	}
	if text, _ := backupNudge(s.getConfig(), time.Now().Add(15*24*time.Hour)); text == "" {
		t.Error("a two-week-old backup isn't mentioned")
	}
}

func TestYearlyOptOutReminder(t *testing.T) {
	s := checkServer(t, smtptest.Start(t), nil) // a South African profile
	p := s.activeProfile(loopbackRequest(http.MethodGet, "/", nil))
	opens := yearlyReminders[0].Opens

	before := s.remindersFor(p, opens.Add(-24*time.Hour))
	if len(before) != 1 || before[0].Due || !before[0].Upcoming {
		t.Fatalf("before the registry opens: %+v", before)
	}
	if len(s.dueReminders(p, opens.Add(time.Hour))) != 1 {
		t.Fatal("not due once the registry opens")
	}
	done := opens.AddDate(0, 2, 0)
	if err := s.historyStore.ReminderDone(p.ID, "za-opt-out-registry", done); err != nil {
		t.Fatal(err)
	}
	if len(s.dueReminders(p, done.AddDate(0, 11, 0))) != 0 {
		t.Error("due again within the year")
	}
	if v := s.dueReminders(p, done.AddDate(1, 0, 0)); len(v) != 1 || !v[0].NextDue.Equal(done.AddDate(1, 0, 0)) {
		t.Errorf("not due 12 months after it was done: %+v", v)
	}

	page := checkGET(s, "/tasks").Body.String()
	if !strings.Contains(page, `id="yearly"`) || !strings.Contains(page, "National Opt-Out Registry") || !strings.Contains(page, "from 1 May 2027") {
		t.Error("Tasks page has no yearly reminder")
	}

	other := p
	other.Country = "GB"
	if len(s.remindersFor(other, opens.AddDate(1, 0, 0))) != 0 {
		t.Error("a non-South-African profile gets the reminder")
	}
}
