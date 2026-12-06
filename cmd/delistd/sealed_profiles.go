package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/drumandbytes/delistd/internal/config"
)

// askProfilePassphrase reads an encrypted profile's passphrase from the
// terminal without echoing it. Replaceable in tests.
var askProfilePassphrase = func(label string) (string, error) { return readSecret(label) }

// unlockIfLocked opens the encrypted profile id for this run, asking its
// passphrase up to three times. A run with no terminal gets LockedError.
func unlockIfLocked(cfg *config.Config, id string) error {
	if id == "" || !cfg.IsLocked(id) {
		return nil
	}
	for attempt := 0; attempt < 3; attempt++ {
		pass, err := askProfilePassphrase(fmt.Sprintf("Passphrase for profile %q: ", id))
		if err != nil {
			return &config.LockedError{ID: id}
		}
		err = cfg.UnlockProfile(id, pass)
		if err == nil {
			return nil
		}
		if !errors.Is(err, config.ErrWrongProfilePassphrase) {
			return err
		}
		fmt.Fprintln(os.Stderr, "Wrong passphrase.")
	}
	return config.ErrWrongProfilePassphrase
}

// askNewProfilePassphrase asks for a new passphrase twice.
func askNewProfilePassphrase(id string) (string, error) {
	pass, err := askProfilePassphrase(fmt.Sprintf("New passphrase for profile %q (at least %d characters): ", id, config.MinProfilePassphrase))
	if err != nil {
		return "", fmt.Errorf("a passphrase has to be typed at a terminal: %w", err)
	}
	if len([]rune(pass)) < config.MinProfilePassphrase {
		return "", fmt.Errorf("the passphrase must be at least %d characters", config.MinProfilePassphrase)
	}
	again, err := askProfilePassphrase("Type it again: ")
	if err != nil {
		return "", err
	}
	if again != pass {
		return "", errors.New("the passphrases don't match")
	}
	return pass, nil
}

const sealedHeadsUp = `Keep the passphrase safe: there is no recovery. Without it the profile can only be deleted ('delistd profile remove').
The details are encrypted for this machine and user too: on another machine, add the profile again.
Scheduled runs can't ask for it, so they skip this profile; send for it from the web UI (after logging in) or with --profile.`
