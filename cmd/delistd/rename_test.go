package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, _ := os.Pipe()
	old := os.Stderr
	os.Stderr = w
	fn()
	_ = w.Close()
	os.Stderr = old
	out, _ := io.ReadAll(r)
	return string(out)
}

func TestQuietCommands(t *testing.T) {
	root := newRootCmd()
	for _, name := range []string{"serve", "init", "mcp", "list-brokers"} {
		c, _, err := root.Find([]string{name})
		if err != nil || !quietCommand(c) {
			t.Errorf("%s should be quiet (err=%v)", name, err)
		}
	}
	c, _, _ := root.Find([]string{"auto"})
	if quietCommand(c) {
		t.Error("auto runs the scheduled cycle, so it must be allowed to migrate the schedule")
	}
}

func TestMigrateScheduleSaysNothingWithNothingInstalled(t *testing.T) {
	e := newCLIEnv(t, manualConfig) // a temp HOME with no OS schedule in it
	c, _, _ := newRootCmd().Find([]string{"status"})
	out := captureStderr(t, func() { migrateSchedule(c) })
	if out != "" {
		t.Errorf("unexpected output with nothing to migrate: %q", out)
	}
	_ = e
}

// A schedule it can't read is worth a warning that names the fix, not silence.
func TestMigrateScheduleWarnsWhenItCannotRead(t *testing.T) {
	e := newCLIEnv(t, manualConfig)
	switch runtime.GOOS {
	case "darwin":
		if err := os.MkdirAll(filepath.Join(e.home, "Library", "LaunchAgents", "com.drumandbytes.eraser.auto.plist"), 0o755); err != nil {
			t.Fatal(err)
		}
	case "linux":
		dir := filepath.Join(e.home, ".config", "systemd", "user")
		if err := os.MkdirAll(filepath.Join(dir, "eraser-auto.service"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "eraser-auto.timer"), []byte("[Timer]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	default:
		t.Skip("no OS scheduler on " + runtime.GOOS)
	}
	c, _, _ := newRootCmd().Find([]string{"status"})
	out := captureStderr(t, func() { migrateSchedule(c) })
	if !strings.Contains(out, "could not move your OS schedule") || !strings.Contains(out, "schedule install") {
		t.Errorf("warning = %q", out)
	}
}
