package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const pass = "correct horse battery"

func fixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range map[string]string{
		"config.yaml":            "profiles: []\n",
		"brokers.local.yaml":     "brokers: []\n",
		"auto.log":               "not backed up",
		"screenshots/task-1.png": "png",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func fakeSnap(dst string) error { return os.WriteFile(dst, []byte("SQLite snapshot"), 0o600) }

func TestRoundTrip(t *testing.T) {
	src := fixture(t)
	folder := filepath.Join(t.TempDir(), "Expunge backups") // parent exists, folder doesn't
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.Local)
	path, err := Create(src, folder, pass, "test", fakeSnap, now)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if bytes.Contains(raw, []byte("profiles")) || bytes.Contains(raw, []byte("SQLite")) {
		t.Fatal("backup isn't encrypted")
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	if _, err := Read(path, "wrong password!"); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("wrong password: %v", err)
	}
	raw[len(raw)-1] ^= 1
	tampered := filepath.Join(t.TempDir(), "x"+Ext)
	_ = os.WriteFile(tampered, raw, 0o600)
	if _, err := Read(tampered, pass); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("tampered file opened: %v", err)
	}

	c, err := Read(path, pass)
	if err != nil {
		t.Fatal(err)
	}
	if string(c.Files["history.db"]) != "SQLite snapshot" || string(c.Files["screenshots/task-1.png"]) != "png" {
		t.Errorf("contents: %v", c.Manifest.Files)
	}
	if _, ok := c.Files["auto.log"]; ok {
		t.Error("log was backed up")
	}

	dst := fixture(t)
	_ = os.WriteFile(filepath.Join(dst, "config.yaml"), []byte("newer"), 0o600)
	aside, err := Restore(c, dst, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "config.yaml")); string(b) != "profiles: []\n" {
		t.Errorf("config not restored: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(aside, "config.yaml")); string(b) != "newer" {
		t.Error("the replaced config wasn't kept")
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "history.db")); string(b) != "SQLite snapshot" {
		t.Error("history not restored")
	}
}

func TestMissingDriveAndShortPassword(t *testing.T) {
	src := fixture(t)
	gone := filepath.Join(t.TempDir(), "unplugged", "Expunge backups")
	if _, err := Create(src, gone, pass, "test", fakeSnap, time.Now()); !errors.Is(err, ErrNoFolder) {
		t.Errorf("missing drive: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(gone)); err == nil {
		t.Error("created the drive's folder")
	}
	if _, err := Create(src, t.TempDir(), "short", "test", fakeSnap, time.Now()); err == nil {
		t.Error("short password accepted")
	}
}

func TestCraftedArchiveCantEscape(t *testing.T) {
	var arch bytes.Buffer
	gz := gzip.NewWriter(&arch)
	tw := tar.NewWriter(gz)
	_ = writeEntry(tw, "manifest.json", []byte(`{"created_at":"2026-12-07T00:00:00Z"}`), time.Now())
	_ = writeEntry(tw, "screenshots/../../evil", []byte("x"), time.Now())
	_ = tw.Close()
	_ = gz.Close()
	file := filepath.Join(t.TempDir(), "evil"+Ext)
	_ = os.WriteFile(file, seal(arch.Bytes(), pass), 0o600)
	if _, err := Read(file, pass); err == nil {
		t.Fatal("an archive entry outside the config folder was accepted")
	}
}

func TestListPruneDue(t *testing.T) {
	src, folder := fixture(t), t.TempDir()
	start := time.Date(2026, 1, 1, 9, 0, 0, 0, time.Local)
	for i := range 5 {
		if _, err := Create(src, folder, pass, "test", nil, start.AddDate(0, 0, 7*i)); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.WriteFile(filepath.Join(folder, "notes.txt"), nil, 0o600)
	if n, err := Prune(folder, 3); err != nil || n != 2 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	list, _ := List(folder)
	if len(list) != 3 || list[0].Name != "expunge-backup-2026-01-29-090000"+Ext {
		t.Errorf("list: %+v", list)
	}
	if _, err := os.Stat(filepath.Join(folder, "notes.txt")); err != nil {
		t.Error("prune touched another file")
	}
	newest := start.AddDate(0, 0, 28)
	if Due(folder, 7*24*time.Hour, newest.AddDate(0, 0, 3)) || !Due(folder, 7*24*time.Hour, newest.AddDate(0, 0, 7)) {
		t.Error("due-ness doesn't follow the newest backup")
	}
	if !Due(filepath.Join(folder, "none"), time.Hour, newest) {
		t.Error("an empty folder isn't due")
	}
}
