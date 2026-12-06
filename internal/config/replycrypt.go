package config

import (
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"sync"

	"github.com/drumandbytes/delistd/internal/history"
)

// Reply encryption for encrypted profiles. A reply arrives while the profile
// may be locked (an inbox scan, a scheduled run), so it is encrypted to the
// profile's public reply key, kept in config.yaml in the clear: an ephemeral
// X25519 key agreement, HKDF-SHA256, then AES-256-GCM, with the profile ID as
// additional data. Stored as "enc:r1:" + base64(ephemeral public key ||
// nonce || ciphertext). Only the private key, inside the sealed profile and
// in memory while it's unlocked, opens it.

const replyInfo = "delistd/reply/v1/"

var (
	pubsMu sync.Mutex
	pubs   = map[string][]byte{} // reply public keys by lower-case profile ID
)

func newReplyPrivate() []byte {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		panic(err) // crypto/rand failing is not recoverable
	}
	return k.Bytes()
}

func replyPublicOf(k *profileKey) string {
	if k == nil || len(k.replyPriv) == 0 {
		return ""
	}
	priv, err := ecdh.X25519().NewPrivateKey(k.replyPriv)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes())
}

func setReplyPublic(id, pub string) {
	pubsMu.Lock()
	defer pubsMu.Unlock()
	if pub == "" {
		delete(pubs, strings.ToLower(id))
		return
	}
	if b, err := base64.StdEncoding.DecodeString(pub); err == nil && len(b) == 32 {
		pubs[strings.ToLower(id)] = b
	}
}

func replyPublic(id string) []byte {
	pubsMu.Lock()
	defer pubsMu.Unlock()
	return pubs[strings.ToLower(id)]
}

func replyKey(shared, ephPub, recipient []byte, id string) []byte {
	info := replyInfo + strings.ToLower(id) + string(ephPub) + string(recipient)
	key, _ := hkdf.Key(sha256.New, shared, nil, info, 32)
	return key
}

// ReplyCipher encrypts and opens stored reply bodies for encrypted profiles.
// cmd/delistd installs it as history.Replies.
type ReplyCipher struct{}

// SealReply encrypts plain for profileID; ok is false when the profile has no
// reply key (it isn't encrypted), and the body is stored as it is.
func (ReplyCipher) SealReply(profileID, plain string) (string, bool) {
	recipient := replyPublic(profileID)
	if recipient == nil {
		return "", false
	}
	pub, err := ecdh.X25519().NewPublicKey(recipient)
	if err != nil {
		return "", false
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", false
	}
	shared, err := eph.ECDH(pub)
	if err != nil {
		return "", false
	}
	ephPub := eph.PublicKey().Bytes()
	gcm := aeadFor(replyKey(shared, ephPub, recipient, profileID))
	nonce := randomBytes(gcm.NonceSize())
	out := append(append([]byte{}, ephPub...), nonce...)
	out = gcm.Seal(out, nonce, []byte(plain), []byte(replyInfo+strings.ToLower(profileID)))
	return history.SealedReplyPrefix + base64.StdEncoding.EncodeToString(out), true
}

// OpenReply decrypts a sealed body; ok is false while the profile is locked
// (or the value is damaged).
func (ReplyCipher) OpenReply(profileID, sealed string) (string, bool) {
	k := keyFor(profileID)
	if k == nil || len(k.replyPriv) == 0 {
		return "", false
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, history.SealedReplyPrefix))
	if err != nil || len(raw) < 32+12 {
		return "", false
	}
	priv, err := ecdh.X25519().NewPrivateKey(k.replyPriv)
	if err != nil {
		return "", false
	}
	ephPub := raw[:32]
	eph, err := ecdh.X25519().NewPublicKey(ephPub)
	if err != nil {
		return "", false
	}
	shared, err := priv.ECDH(eph)
	if err != nil {
		return "", false
	}
	gcm := aeadFor(replyKey(shared, ephPub, priv.PublicKey().Bytes(), profileID))
	plain, err := gcm.Open(nil, raw[32:44], raw[44:], []byte(replyInfo+strings.ToLower(profileID)))
	if err != nil {
		return "", false
	}
	return string(plain), true
}
