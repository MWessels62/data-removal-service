package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/drumandbytes/delistd/internal/backup"
	"github.com/drumandbytes/delistd/internal/smtptest"
)

func TestBackupWeeklyCheckAndRestore(t *testing.T) {
	rl := smtptest.Start(t)
	folder := filepath.Join(t.TempDir(), "Expunge backups")
	e := newCheckEnv(t, checkConfig(rl, "backup:\n  folder: "+folder+"\n  password: a long backup pass\n  weekly: true\n"))

	// The scheduled run makes one, and only one, per week.
	out, err := e.run(t, "", "auto", "--once")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Weekly backup saved")
	if _, err := e.run(t, "", "auto", "--once"); err != nil {
		t.Fatal(err)
	}
	list, _ := backup.List(folder)
	if len(list) != 1 {
		t.Fatalf("%d backups after two runs in a week, want 1", len(list))
	}
	raw, _ := os.ReadFile(list[0].Path)
	for _, v := range privateValues {
		if strings.Contains(string(raw), v) {
			t.Fatalf("backup file shows %q", v)
		}
	}

	scriptedSecrets(t, "wrong password here")
	if _, err := e.run(t, "", "backup", "check", list[0].Path); err == nil {
		t.Error("check opened the backup with the wrong password")
	}
	scriptedSecrets(t, "a long backup pass")
	out, err = e.run(t, "", "backup", "check", list[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "history.db")
	mustContain(t, out, "config.yaml")

	// Restore over a changed config: the backup's comes back, the newer one is kept aside.
	orig, _ := os.ReadFile(e.cfgPath)
	if err := os.WriteFile(e.cfgPath, []byte("changed: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	scriptedSecrets(t, "a long backup pass")
	out, err = e.run(t, "", "backup", "restore", "--yes", list[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "Restored")
	got, _ := os.ReadFile(e.cfgPath)
	if string(got) != string(orig) {
		t.Error("config.yaml wasn't restored")
	}
	asides, _ := filepath.Glob(filepath.Join(filepath.Dir(e.cfgPath), "before-restore-*", "config.yaml"))
	if len(asides) != 1 {
		t.Fatalf("replaced files not kept: %v", asides)
	}
	if b, _ := os.ReadFile(asides[0]); string(b) != "changed: true\n" {
		t.Error("kept the wrong config aside")
	}
}
