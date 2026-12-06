package main

import (
	"os"
	"strings"
	"testing"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/smtptest"
)

func withProfilePassphrases(t *testing.T, answers ...string) {
	t.Helper()
	saved := askProfilePassphrase
	i := 0
	askProfilePassphrase = func(string) (string, error) {
		if i >= len(answers) {
			return "", os.ErrClosed
		}
		i++
		return answers[i-1], nil
	}
	t.Cleanup(func() { askProfilePassphrase = saved; config.LockAllProfiles() })
}

const sealPass = "a long enough passphrase"

// Lines for `profile add`: id, first, middle, last, email, address, city,
// state, zip, country, phone, date of birth, separate mail account.
const realProfileAnswers = "real\nRealfirst\n\nSecretlast\nreal.me@example.org\n42 Hidden Road\nCape Town\n\n8001\nZA\n+27 21 555 0101\n1985-05-05\nn\n"

var realDetails = []string{"Realfirst", "Secretlast", "real.me@example.org", "42 Hidden Road", "+27 21 555 0101", "1985-05-05"}

func TestProfileAddSealedNeverWritesPlainText(t *testing.T) {
	e := newCheckEnv(t, checkConfig(smtptest.Start(t), ""))
	withProfilePassphrases(t, sealPass, sealPass)
	out, err := e.run(t, realProfileAnswers, "profile", "add", "--seal")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, `Added profile "real", encrypted`)
	raw, _ := os.ReadFile(e.cfgPath)
	for _, v := range realDetails {
		if strings.Contains(string(raw), v) {
			t.Errorf("config.yaml contains %q", v)
		}
	}
	config.LockAllProfiles()

	out, err = e.run(t, "", "profile", "list")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "real\n  🔒 encrypted and locked")

	// Without --profile the test profile is used; the locked one is untouched.
	if out, err := e.run(t, "", "pipeline"); err != nil || strings.Contains(out, "Realfirst") {
		t.Errorf("pipeline without --profile: %v", err)
	}

	// --profile real asks for the passphrase: wrong three times fails...
	withProfilePassphrases(t, "nope", "still nope", "no")
	if _, err := e.run(t, "", "pipeline", "--profile", "real"); err == nil || !strings.Contains(err.Error(), "wrong passphrase") {
		t.Errorf("wrong passphrase: %v", err)
	}
	// ...and with no terminal it says the profile is locked.
	withProfilePassphrases(t)
	if _, err := e.run(t, "", "pipeline", "--profile", "real"); err == nil || !strings.Contains(err.Error(), "encrypted and locked") {
		t.Errorf("no terminal: %v", err)
	}
	// The right one opens it for this run.
	withProfilePassphrases(t, "wrong first", sealPass)
	if out, err := e.run(t, "", "pipeline", "--profile", "real"); err != nil || !strings.Contains(out, "Pipeline Status") {
		t.Fatalf("right passphrase: %v\n%s", err, out)
	}
}

func TestProfileSealUnsealAndRemoveLocked(t *testing.T) {
	e := newCheckEnv(t, checkConfig(smtptest.Start(t), ""))
	withProfilePassphrases(t)
	if _, err := e.run(t, realProfileAnswers, "profile", "add"); err != nil {
		t.Fatal(err)
	}
	withProfilePassphrases(t, sealPass, "a different one!!")
	if _, err := e.run(t, "", "profile", "seal", "real"); err == nil || !strings.Contains(err.Error(), "don't match") {
		t.Errorf("mismatched passphrases: %v", err)
	}
	withProfilePassphrases(t, "short", "short")
	if _, err := e.run(t, "", "profile", "seal", "real"); err == nil || !strings.Contains(err.Error(), "at least 10") {
		t.Errorf("short passphrase: %v", err)
	}
	withProfilePassphrases(t, sealPass, sealPass)
	out, err := e.run(t, "", "profile", "seal", "real")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, "is encrypted", "plain text")
	raw, _ := os.ReadFile(e.cfgPath)
	if strings.Contains(string(raw), "42 Hidden Road") {
		t.Error("sealing left the address in config.yaml")
	}
	config.LockAllProfiles()

	withProfilePassphrases(t, sealPass)
	if _, err := e.run(t, "yes\n", "profile", "unseal", "real"); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(e.cfgPath)
	if !strings.Contains(string(raw), "42 Hidden Road") || strings.Contains(string(raw), "sealed:") {
		t.Error("unseal didn't store the details in plain text")
	}

	// Seal again, lock, and remove it without the passphrase.
	withProfilePassphrases(t, sealPass, sealPass)
	if _, err := e.run(t, "", "profile", "seal", "real"); err != nil {
		t.Fatal(err)
	}
	config.LockAllProfiles()
	withProfilePassphrases(t)
	if out, _ := e.run(t, "no\n", "profile", "remove", "real"); !strings.Contains(out, "Cancelled") {
		t.Error("removing a locked profile didn't ask to type its ID")
	}
	if _, err := e.run(t, "real\n", "profile", "remove", "real"); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(e.cfgPath)
	if strings.Contains(string(raw), "id: real") {
		t.Error("the locked profile is still in config.yaml")
	}
}

// A remembered profile takes part in a scheduled run; a forgotten one is skipped.
func TestAutoOpensRememberedProfile(t *testing.T) {
	rl := smtptest.Start(t)
	e := newCheckEnv(t, checkConfig(rl, "  flow: check_first\n"))
	withProfilePassphrases(t, sealPass, sealPass)
	if _, err := e.run(t, realProfileAnswers, "profile", "add", "--seal"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = config.ForgetProfile("real") })
	config.LockAllProfiles()

	out, err := e.run(t, "", "auto", "--once")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, `Skipping profile "real"`)

	withProfilePassphrases(t, sealPass)
	if out, err := e.run(t, "", "profile", "remember", "real"); err != nil || !strings.Contains(out, "remembered in your login keyring") {
		t.Fatalf("remember: %v\n%s", err, out)
	}
	config.LockAllProfiles()
	out, err = e.run(t, "", "auto", "--once")
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, out, `Opened encrypted profile "real" from your login keyring`)
	if strings.Contains(out, `Skipping profile "real"`) {
		t.Error("a remembered profile was skipped")
	}
	got := false
	for _, to := range rl.Recipients() {
		if strings.HasPrefix(to, "io@za-") {
			got = true
		}
	}
	if !got {
		t.Error("the remembered profile's checks weren't sent")
	}

	if _, err := e.run(t, "", "profile", "forget", "real"); err != nil {
		t.Fatal(err)
	}
	config.LockAllProfiles()
	if out, _ := e.run(t, "", "auto", "--once"); !strings.Contains(out, `Skipping profile "real"`) {
		t.Error("a forgotten profile wasn't skipped")
	}
}
