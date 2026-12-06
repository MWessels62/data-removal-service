package history

import (
	"fmt"
	"strings"
)

// SealedReplyPrefix starts a reply body stored encrypted for an encrypted
// profile (see config/replycrypt.go).
const SealedReplyPrefix = "enc:r1:"

// ReplySealer encrypts reply bodies for encrypted profiles and opens them
// while the profile is unlocked.
type ReplySealer interface {
	// SealReply returns plain encrypted for profileID; ok is false when the
	// profile isn't encrypted and the body is stored as it is.
	SealReply(profileID, plain string) (sealed string, ok bool)
	// OpenReply decrypts a sealed body; ok is false while it's locked.
	OpenReply(profileID, sealed string) (plain string, ok bool)
}

// Replies is installed by the program (cmd/delistd). nil stores every body as
// given, which is how the package behaves on its own and in most tests.
var Replies ReplySealer

// sealBody is the form of body to store for profileID.
func sealBody(profileID, body string) string {
	if Replies == nil || body == "" || strings.HasPrefix(body, SealedReplyPrefix) {
		return body
	}
	if sealed, ok := Replies.SealReply(normalizeProfileID(profileID), body); ok {
		return sealed
	}
	return body
}

// openBody is the readable form of a stored body: sealed reports a body that
// is encrypted and couldn't be opened (the profile is locked), returned empty.
func openBody(profileID, stored string) (body string, sealed bool) {
	if !strings.HasPrefix(stored, SealedReplyPrefix) {
		return stored, false
	}
	if Replies != nil {
		if plain, ok := Replies.OpenReply(normalizeProfileID(profileID), stored); ok {
			return plain, false
		}
	}
	return "", true
}

// SealRepliesFor encrypts the stored reply bodies of profileID that are still
// in plain text, after the profile is encrypted. It returns how many changed.
func (s *Store) SealRepliesFor(profileID string) (int, error) {
	return s.rewriteBodies(profileID, func(stored string) (string, bool) {
		if stored == "" || strings.HasPrefix(stored, SealedReplyPrefix) {
			return "", false
		}
		sealed := sealBody(profileID, stored)
		return sealed, sealed != stored
	})
}

// UnsealRepliesFor decrypts profileID's stored reply bodies, before its
// encryption is removed. The profile must be unlocked.
func (s *Store) UnsealRepliesFor(profileID string) (int, error) {
	return s.rewriteBodies(profileID, func(stored string) (string, bool) {
		if !strings.HasPrefix(stored, SealedReplyPrefix) {
			return "", false
		}
		plain, sealed := openBody(profileID, stored)
		return plain, !sealed
	})
}

func (s *Store) rewriteBodies(profileID string, change func(stored string) (string, bool)) (int, error) {
	profileID = normalizeProfileID(profileID)
	rows, err := s.db.Query(`SELECT id, COALESCE(email_body, '') FROM broker_responses WHERE profile_id = ?`, profileID)
	if err != nil {
		return 0, fmt.Errorf("failed to read replies: %w", err)
	}
	type row struct {
		id   int64
		body string
	}
	var todo []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.body); err != nil {
			_ = rows.Close()
			return 0, err
		}
		if nb, ok := change(r.body); ok {
			todo = append(todo, row{r.id, nb})
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, r := range todo {
		if _, err := s.db.Exec(`UPDATE broker_responses SET email_body = ? WHERE id = ? AND profile_id = ?`, r.body, r.id, profileID); err != nil {
			return 0, fmt.Errorf("failed to rewrite reply %d: %w", r.id, err)
		}
	}
	return len(todo), nil
}
