package config

import (
	"strings"
	"testing"
)

func TestRememberAndUnlockFromKeyring(t *testing.T) {
	path := sealedConfig(t)
	t.Cleanup(func() { _ = ForgetProfile("real") })
	cfg, _ := Load(path)
	if err := cfg.RememberProfile("real"); err == nil {
		t.Error("remembered a locked profile")
	}
	if ok, err := cfg.UnlockFromKeyring("real"); ok || err != nil {
		t.Fatalf("nothing remembered yet: %v %v", ok, err)
	}
	if err := cfg.UnlockProfile("real", pass); err != nil {
		t.Fatal(err)
	}
	if err := cfg.RememberProfile("real"); err != nil {
		t.Fatal(err)
	}
	if !IsRemembered("real") {
		t.Fatal("not remembered")
	}
	secret, _ := keyringGet(keyringService, keyringUser("real"))
	if strings.Contains(secret, pass) {
		t.Error("the keyring holds the passphrase")
	}

	// An unattended run: nothing in memory, the keyring opens it.
	LockAllProfiles()
	cfg, _ = Load(path)
	ok, err := cfg.UnlockFromKeyring("real")
	if !ok || err != nil {
		t.Fatalf("UnlockFromKeyring = %v, %v", ok, err)
	}
	if p, err := cfg.GetProfile("real"); err != nil || p.Address != "42 Hidden Road" {
		t.Fatalf("opened from keyring: %+v %v", p, err)
	}

	// Unsealing forgets it.
	if err := cfg.UnsealProfile("real"); err != nil {
		t.Fatal(err)
	}
	if IsRemembered("real") {
		t.Error("still remembered after unseal")
	}
}

func TestDamagedRememberedKeyIsForgotten(t *testing.T) {
	path := sealedConfig(t)
	if err := keyringSet(keyringService, keyringUser("real"), "bm90IGEga2V5"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := Load(path)
	if ok, err := cfg.UnlockFromKeyring("real"); ok || err == nil || !strings.Contains(err.Error(), "forgotten") {
		t.Errorf("damaged key: %v %v", ok, err)
	}
	if IsRemembered("real") {
		t.Error("the damaged key is still there")
	}
}
