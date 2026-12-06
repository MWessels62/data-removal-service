package config

import (
	"errors"
	"os"
	"strings"
	"testing"
)

const twoProfiles = `profiles:
  - id: test
    first_name: Testa
    last_name: Person
    email: test@example.com
  - id: real
    first_name: Realname
    last_name: Secretsurname
    email: real.person@example.org
    address: 42 Hidden Road
    phone: "+27 21 555 0101"
    date_of_birth: "1985-05-05"
email:
  from: test@example.com
  smtp:
    host: smtp.example.com
    port: 465
`

var realValues = []string{"Realname", "Secretsurname", "real.person@example.org", "42 Hidden Road", "+27 21 555 0101", "1985-05-05"}

const pass = "correct horse battery"

// resetKeys forgets every profile and reply key this process holds, so tests
// don't see each other's.
func resetKeys() {
	LockAllProfiles()
	pubsMu.Lock()
	pubs = map[string][]byte{}
	pubsMu.Unlock()
}

func sealedConfig(t *testing.T) string {
	t.Helper()
	resetKeys()
	t.Cleanup(resetKeys)
	path := writeTestConfig(t, twoProfiles)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SealProfile("real", pass); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	LockAllProfiles()
	return path
}

func assertNoRealValues(t *testing.T, what, text string) {
	t.Helper()
	for _, v := range realValues {
		if strings.Contains(text, v) {
			t.Errorf("%s contains %q", what, v)
		}
	}
}

func TestSealedProfileIsEncryptedOnDisk(t *testing.T) {
	path := sealedConfig(t)
	raw, _ := os.ReadFile(path)
	assertNoRealValues(t, "config.yaml", string(raw))
	if !strings.Contains(string(raw), "id: real") || !strings.Contains(string(raw), "sealed: "+sealedPrefix) || !strings.Contains(string(raw), "Testa") {
		t.Errorf("config.yaml:\n%s", raw)
	}
}

func TestLockedProfileIsInvisibleAndKept(t *testing.T) {
	path := sealedConfig(t)
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.GetProfiles(); len(got) != 1 || got[0].ID != "test" {
		t.Fatalf("GetProfiles = %+v", got)
	}
	if ids := cfg.LockedProfileIDs(); len(ids) != 1 || ids[0] != "real" {
		t.Errorf("LockedProfileIDs = %v", ids)
	}
	var locked *LockedError
	if _, err := cfg.GetProfile("real"); !errors.As(err, &locked) {
		t.Errorf("GetProfile(real) = %v, want LockedError", err)
	}
	// With the locked one out of the way, a single profile resolves without --profile.
	if p, err := cfg.GetProfile(""); err != nil || p.ID != "test" {
		t.Errorf("GetProfile(\"\") = %v, %v", p.ID, err)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("Validate with a locked profile: %v", err)
	}

	// Editing the other profile and saving keeps the locked one, still sealed.
	cfg.Profiles[0].City = "Cape Town"
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	assertNoRealValues(t, "config.yaml after editing the test profile", string(raw))
	again, _ := Load(path)
	if !again.IsLocked("real") || again.Profiles[0].City != "Cape Town" {
		t.Errorf("after save: locked %v, city %q", again.IsLocked("real"), again.Profiles[0].City)
	}
}

func TestUnlockLockAndWrongPassphrase(t *testing.T) {
	path := sealedConfig(t)
	cfg, _ := Load(path)
	if err := cfg.UnlockProfile("real", "not the passphrase"); !errors.Is(err, ErrWrongProfilePassphrase) {
		t.Fatalf("wrong passphrase: %v", err)
	}
	if !cfg.IsLocked("real") {
		t.Fatal("a wrong passphrase unlocked it")
	}
	if err := cfg.UnlockProfile("real", pass); err != nil {
		t.Fatal(err)
	}
	p, err := cfg.GetProfile("real")
	if err != nil || p.Address != "42 Hidden Road" || p.DateOfBirth != "1985-05-05" {
		t.Fatalf("unlocked profile = %+v, %v", p, err)
	}
	// Later loads in this process open it too, and saving keeps it encrypted.
	again, _ := Load(path)
	if again.IsLocked("real") {
		t.Fatal("a fresh Load doesn't use the unlocked key")
	}
	if err := Save(path, again); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	assertNoRealValues(t, "config.yaml saved while unlocked", string(raw))

	LockProfile("real")
	locked, _ := Load(path)
	if !locked.IsLocked("real") {
		t.Error("LockProfile didn't lock it")
	}
}

func TestSealedValueIsBoundToItsProfileID(t *testing.T) {
	path := sealedConfig(t)
	raw, _ := os.ReadFile(path)
	// Move the ciphertext to another ID: it must not open there.
	moved := strings.Replace(string(raw), "id: real", "id: other", 1)
	if err := os.WriteFile(path, []byte(moved), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, _ := Load(path)
	if err := cfg.UnlockProfile("other", pass); !errors.Is(err, ErrWrongProfilePassphrase) {
		t.Errorf("a sealed value moved to another ID opened: %v", err)
	}
}

func TestSealRules(t *testing.T) {
	t.Cleanup(LockAllProfiles)
	cfg, _ := Load(writeTestConfig(t, twoProfiles))
	if err := cfg.SealProfile("real", "short"); err == nil || !strings.Contains(err.Error(), "at least 10") {
		t.Errorf("short passphrase: %v", err)
	}
	if err := cfg.SealProfile("nobody", pass); err == nil {
		t.Error("sealed a profile that doesn't exist")
	}
}

func TestUnsealWritesPlainAgain(t *testing.T) {
	path := sealedConfig(t)
	cfg, _ := Load(path)
	if err := cfg.UnsealProfile("real"); err == nil {
		t.Error("unsealed a locked profile")
	}
	if err := cfg.UnlockProfile("real", pass); err != nil {
		t.Fatal(err)
	}
	if err := cfg.UnsealProfile("real"); err != nil {
		t.Fatal(err)
	}
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "sealed:") || !strings.Contains(string(raw), "42 Hidden Road") {
		t.Errorf("after unseal:\n%s", raw)
	}
}

func TestCarryLockedAndRemoveLocked(t *testing.T) {
	path := sealedConfig(t)
	existing, _ := Load(path)
	fresh := &Config{Profiles: existing.GetProfiles(), Email: existing.Email}
	fresh.CarryLocked(existing)
	if err := Save(path, fresh); err != nil {
		t.Fatal(err)
	}
	if again, _ := Load(path); !again.IsLocked("real") {
		t.Fatal("a fresh config saved over the file dropped the locked profile")
	}
	again, _ := Load(path)
	if !again.RemoveLockedProfile("real") {
		t.Fatal("RemoveLockedProfile found nothing")
	}
	if err := Save(path, again); err != nil {
		t.Fatal(err)
	}
	if final, _ := Load(path); final.IsLocked("real") {
		t.Error("the removed profile came back")
	}
}
