package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/zalando/go-keyring"
)

// Remembering an encrypted profile stores its derived key (salt and key,
// never the passphrase) in the login keyring of the person's desktop session
// (GNOME Keyring or KWallet through the Secret Service, the macOS Keychain,
// or the Windows Credential Manager). Unattended runs ('delistd auto', and so
// the OS schedule and in-app automation) open it from there, so a remembered
// profile is also covered by scheduled sends and reminders. Anyone who can use
// the logged-in desktop session can read the keyring, so this trades some
// protection for automation, and is opt-in per profile.

const keyringService = "delistd"

// The keyring calls, replaceable in tests (keyring.MockInit swaps the backend).
var (
	keyringSet    = keyring.Set
	keyringGet    = keyring.Get
	keyringDelete = keyring.Delete
)

func keyringUser(id string) string { return "profile:" + strings.ToLower(id) }

// RememberProfile stores the unlocked profile id's key in the login keyring.
func (c *Config) RememberProfile(id string) error {
	if !c.IsSealed(id) || c.IsLocked(id) {
		return fmt.Errorf("profile %q must be encrypted and logged in to before it can be remembered", id)
	}
	k := keyFor(id)
	if k == nil {
		return &LockedError{ID: id}
	}
	secret := base64.StdEncoding.EncodeToString(append(append([]byte{}, k.salt...), k.key...))
	if err := keyringSet(keyringService, keyringUser(id), secret); err != nil {
		return fmt.Errorf("could not store it in the login keyring: %w", err)
	}
	return nil
}

// ForgetProfile removes id's key from the login keyring. Forgetting one that
// isn't remembered is not an error.
func ForgetProfile(id string) error {
	if err := keyringDelete(keyringService, keyringUser(id)); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("could not remove it from the login keyring: %w", err)
	}
	return nil
}

// IsRemembered reports whether id's key is in the login keyring.
func IsRemembered(id string) bool {
	_, err := keyringGet(keyringService, keyringUser(id))
	return err == nil
}

// UnlockFromKeyring opens the locked profile id with a key remembered in the
// login keyring. ok is false when none is remembered or the keyring can't be
// reached (no desktop session); err reports a remembered key that no longer
// fits, which is then forgotten.
func (c *Config) UnlockFromKeyring(id string) (ok bool, err error) {
	if !c.IsLocked(id) {
		return false, nil
	}
	secret, err := keyringGet(keyringService, keyringUser(id))
	if err != nil {
		return false, nil
	}
	raw, err := base64.StdEncoding.DecodeString(secret)
	if err != nil || len(raw) != saltSize+32 {
		_ = ForgetProfile(id)
		return false, fmt.Errorf("the key remembered for profile %q is damaged; it was forgotten", id)
	}
	for i, np := range c.locked {
		if !strings.EqualFold(np.ID, id) {
			continue
		}
		salt, key := raw[:saltSize], raw[saltSize:]
		opened, replyPriv, err := openWith(key, np)
		if err != nil {
			_ = ForgetProfile(id)
			return false, fmt.Errorf("the key remembered for profile %q no longer opens it; it was forgotten", id)
		}
		k := &profileKey{salt: append([]byte{}, salt...), key: append([]byte{}, key...), replyPriv: replyPriv}
		if k.replyPriv == nil {
			k.replyPriv = newReplyPrivate()
		}
		opened.ReplyKey = replyPublicOf(k)
		setReplyPublic(np.ID, opened.ReplyKey)
		setKey(np.ID, k)
		c.locked = append(c.locked[:i:i], c.locked[i+1:]...)
		c.Profiles = append(c.Profiles, opened)
		return true, nil
	}
	return false, nil
}
