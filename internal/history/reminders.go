package history

import (
	"database/sql"
	"errors"
	"time"
)

// Reminders that come round on a calendar (the yearly opt-out registry
// check), not from a broker. Only when each was last done is stored; what
// is due is worked out from that.

func (s *Store) migrateReminders() error {
	_, err := s.db.Exec(`CREATE TABLE IF NOT EXISTS reminders (
		profile_id TEXT NOT NULL, reminder TEXT NOT NULL, done_at DATETIME NOT NULL,
		PRIMARY KEY (profile_id, reminder)
	)`)
	return err
}

// ReminderDone records that the profile did the reminder at t.
func (s *Store) ReminderDone(profileID, reminder string, t time.Time) error {
	_, err := s.db.Exec(`INSERT INTO reminders (profile_id, reminder, done_at) VALUES (?, ?, ?)
		ON CONFLICT(profile_id, reminder) DO UPDATE SET done_at = excluded.done_at`,
		normalizeProfileID(profileID), reminder, t.UTC())
	return err
}

// ReminderLastDone returns when the profile last did the reminder; ok is
// false if never.
func (s *Store) ReminderLastDone(profileID, reminder string) (t time.Time, ok bool, err error) {
	err = s.db.QueryRow(`SELECT done_at FROM reminders WHERE profile_id = ? AND reminder = ?`,
		normalizeProfileID(profileID), reminder).Scan(&t)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	return t, err == nil, err
}

// SnapshotTo writes a consistent copy of the database to dst, which must not
// exist, while the app keeps running.
func (s *Store) SnapshotTo(dst string) error {
	_, err := s.db.Exec(`VACUUM INTO ?`, dst)
	return err
}
