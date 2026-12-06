package config

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

// An encrypted ("sealed") profile is stored in config.yaml as its ID plus one
// value: "enc:p1:" + base64(salt || nonce || AES-256-GCM ciphertext). The
// plaintext is the profile's YAML (every field but the ID, mail block
// included). The key is PBKDF2-SHA256 of the profile's own passphrase and
// this machine's secret, as for passphrase-protected mail passwords, so a
// copied config can't be opened elsewhere even with the passphrase. The ID is
// bound in as additional data, so a sealed value can't be moved to another
// profile.
//
// Unlocking keeps only the derived key, in this process's memory, never the
// passphrase. Locking wipes it. A profile that isn't unlocked is held apart
// from Config.Profiles (see Config.locked), so no command or page can use,
// list or overwrite it.

const sealedPrefix = "enc:p1:"

// MinProfilePassphrase is the shortest passphrase a profile can be sealed with.
const MinProfilePassphrase = 10

// sealPending marks a profile to encrypt on the next Save, before it has
// ciphertext of its own.
const sealPending = "pending"

// LockedError is returned for a profile that is encrypted and not unlocked.
type LockedError struct{ ID string }

func (e *LockedError) Error() string {
	return fmt.Sprintf("profile %q is encrypted and locked: log in to it first (in the web UI, or enter its passphrase when the CLI asks)", e.ID)
}

// ErrWrongProfilePassphrase is returned when a passphrase doesn't open a profile.
var ErrWrongProfilePassphrase = errors.New("wrong passphrase for this profile")

type profileKey struct {
	salt, key []byte
}

var (
	keysMu sync.Mutex
	keys   = map[string]*profileKey{} // by lower-case profile ID
)

func keyFor(id string) *profileKey {
	keysMu.Lock()
	defer keysMu.Unlock()
	return keys[strings.ToLower(id)]
}

func setKey(id string, k *profileKey) {
	keysMu.Lock()
	defer keysMu.Unlock()
	if old := keys[strings.ToLower(id)]; old != nil && old != k {
		wipe(old.key)
	}
	keys[strings.ToLower(id)] = k
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func deriveProfileKey(pass string, salt []byte) []byte {
	key, _ := pbkdf2.Key(sha256.New, pass+"\x00"+string(machineSecret()), salt, pbkdf2Rounds, 32)
	return key
}

func profileAAD(id string) []byte { return []byte("delistd/profile/" + strings.ToLower(id)) }

// sealedBody is what a sealed value holds: the profile without its ID.
type sealedBody struct {
	Profile `yaml:",inline"`
	Mail    *MailConfig `yaml:"mail,omitempty"`
}

func sealWith(k *profileKey, np NamedProfile) (string, error) {
	plain, err := yaml.Marshal(sealedBody{Profile: np.Profile, Mail: np.Mail})
	if err != nil {
		return "", err
	}
	gcm := aeadFor(k.key)
	nonce := randomBytes(gcm.NonceSize())
	out := append(append([]byte{}, k.salt...), nonce...)
	sealed := gcm.Seal(out, nonce, plain, profileAAD(np.ID))
	wipe(plain)
	return sealedPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

func splitSealed(s string) (salt, nonce, body []byte, err error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, sealedPrefix))
	if err != nil || !strings.HasPrefix(s, sealedPrefix) || len(raw) < saltSize+12 {
		return nil, nil, nil, errors.New("corrupt encrypted profile")
	}
	return raw[:saltSize], raw[saltSize : saltSize+12], raw[saltSize+12:], nil
}

func openWith(key []byte, np NamedProfile) (NamedProfile, error) {
	_, nonce, body, err := splitSealed(np.Sealed)
	if err != nil {
		return np, err
	}
	plain, err := aeadFor(key).Open(nil, nonce, body, profileAAD(np.ID))
	if err != nil {
		return np, ErrWrongProfilePassphrase
	}
	defer wipe(plain)
	var b sealedBody
	if err := yaml.Unmarshal(plain, &b); err != nil {
		return np, fmt.Errorf("corrupt encrypted profile: %w", err)
	}
	return NamedProfile{ID: np.ID, Profile: b.Profile, Mail: b.Mail, Sealed: np.Sealed}, nil
}

// openSealedProfiles runs in Load: a sealed profile this process has a key
// for is opened in place; any other is moved to c.locked.
func (c *Config) openSealedProfiles() error {
	usable := c.Profiles[:0:0]
	for _, np := range c.Profiles {
		if np.Sealed == "" {
			usable = append(usable, np)
			continue
		}
		if np.ID == "" {
			return fmt.Errorf("profiles: an encrypted profile has no id")
		}
		k := keyFor(np.ID)
		if k == nil {
			c.locked = append(c.locked, NamedProfile{ID: np.ID, Sealed: np.Sealed})
			continue
		}
		opened, err := openWith(k.key, np)
		if err != nil {
			// The key in memory no longer fits (the file changed under us):
			// treat it as locked rather than fail every command.
			c.locked = append(c.locked, NamedProfile{ID: np.ID, Sealed: np.Sealed})
			continue
		}
		usable = append(usable, opened)
	}
	c.Profiles = usable
	return nil
}

// sealProfiles runs in Save on its private copy: every profile marked sealed
// is replaced by its ciphertext, and the locked ones are written back as they
// were read.
func (c *Config) sealProfiles() error {
	out := make([]NamedProfile, 0, len(c.Profiles)+len(c.locked))
	present := map[string]bool{}
	for _, np := range c.Profiles {
		present[strings.ToLower(np.ID)] = true
		if np.Sealed == "" {
			out = append(out, np)
			continue
		}
		k := keyFor(np.ID)
		if k == nil {
			return &LockedError{ID: np.ID}
		}
		sealed, err := sealWith(k, np)
		if err != nil {
			return err
		}
		out = append(out, NamedProfile{ID: np.ID, Sealed: sealed})
	}
	for _, np := range c.locked {
		if !present[strings.ToLower(np.ID)] {
			out = append(out, np)
		}
	}
	c.Profiles, c.locked = out, nil
	return nil
}

// IsLocked reports whether id is an encrypted profile this process hasn't unlocked.
func (c *Config) IsLocked(id string) bool {
	for _, np := range c.locked {
		if strings.EqualFold(np.ID, id) {
			return true
		}
	}
	return false
}

// LockedProfileIDs lists the encrypted profiles that are locked.
func (c *Config) LockedProfileIDs() []string {
	ids := make([]string, 0, len(c.locked))
	for _, np := range c.locked {
		ids = append(ids, np.ID)
	}
	return ids
}

// IsSealed reports whether the usable profile id is an encrypted one.
func (c *Config) IsSealed(id string) bool {
	for _, np := range c.Profiles {
		if strings.EqualFold(np.ID, id) {
			return np.Sealed != ""
		}
	}
	return c.IsLocked(id)
}

// UnlockProfile opens the locked profile id with pass: its key is kept in
// this process, and it joins c.Profiles. Later Loads in this process open it
// too, until LockProfile. It costs one key derivation (about half a second).
func (c *Config) UnlockProfile(id, pass string) error {
	for i, np := range c.locked {
		if !strings.EqualFold(np.ID, id) {
			continue
		}
		salt, _, _, err := splitSealed(np.Sealed)
		if err != nil {
			return err
		}
		key := deriveProfileKey(pass, salt)
		opened, err := openWith(key, np)
		if err != nil {
			wipe(key)
			return err
		}
		setKey(np.ID, &profileKey{salt: append([]byte{}, salt...), key: key})
		c.locked = append(c.locked[:i:i], c.locked[i+1:]...)
		c.Profiles = append(c.Profiles, opened)
		return nil
	}
	if c.IsSealed(id) {
		return nil // already unlocked
	}
	return fmt.Errorf("no locked profile %q", id)
}

// LockProfile forgets id's key in this process (the key bytes are
// overwritten). Callers reload the config, so the opened details go too.
func LockProfile(id string) {
	keysMu.Lock()
	defer keysMu.Unlock()
	if k := keys[strings.ToLower(id)]; k != nil {
		wipe(k.key)
		delete(keys, strings.ToLower(id))
	}
}

// LockAllProfiles is LockProfile for every unlocked profile.
func LockAllProfiles() {
	keysMu.Lock()
	defer keysMu.Unlock()
	for id, k := range keys {
		wipe(k.key)
		delete(keys, id)
	}
}

// SealProfile protects the usable profile id with pass from the next Save on:
// its details are only ever written encrypted. It stays unlocked in this
// process. pass must be at least MinProfilePassphrase characters.
func (c *Config) SealProfile(id, pass string) error {
	if len([]rune(pass)) < MinProfilePassphrase {
		return fmt.Errorf("the passphrase must be at least %d characters", MinProfilePassphrase)
	}
	for i := range c.Profiles {
		if !strings.EqualFold(c.Profiles[i].ID, id) {
			continue
		}
		salt := randomBytes(saltSize)
		setKey(c.Profiles[i].ID, &profileKey{salt: salt, key: deriveProfileKey(pass, salt)})
		c.Profiles[i].Sealed = sealPending
		return nil
	}
	if c.IsLocked(id) {
		return &LockedError{ID: id}
	}
	return fmt.Errorf("no profile %q configured", id)
}

// UnsealProfile removes the encryption from the unlocked profile id: the next
// Save writes its details in plain text again.
func (c *Config) UnsealProfile(id string) error {
	for i := range c.Profiles {
		if strings.EqualFold(c.Profiles[i].ID, id) {
			if c.Profiles[i].Sealed == "" {
				return fmt.Errorf("profile %q isn't encrypted", id)
			}
			c.Profiles[i].Sealed = ""
			LockProfile(id)
			return nil
		}
	}
	if c.IsLocked(id) {
		return &LockedError{ID: id}
	}
	return fmt.Errorf("no profile %q configured", id)
}

// CarryLocked copies from's locked profiles into c, for code that builds a
// fresh Config to save over an existing one: without it the save would drop
// them.
func (c *Config) CarryLocked(from *Config) {
	if from == nil {
		return
	}
	for _, np := range from.locked {
		if !c.IsLocked(np.ID) {
			c.locked = append(c.locked, np)
		}
	}
}

// RemoveLockedProfile drops the locked profile id from the config without
// opening it, for deleting a profile whose passphrase is lost.
func (c *Config) RemoveLockedProfile(id string) bool {
	for i, np := range c.locked {
		if strings.EqualFold(np.ID, id) {
			c.locked = append(c.locked[:i:i], c.locked[i+1:]...)
			return true
		}
	}
	return false
}
