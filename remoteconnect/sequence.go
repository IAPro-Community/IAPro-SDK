package remoteconnect

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
)

// SequenceSchema is applied by the host's existing SQLite migration system.
// Never delete an enrolled identity's row as part of logout, expiry or stop.
const SequenceSchema = `CREATE TABLE IF NOT EXISTS remoteconnect_sequences (
    host_id TEXT PRIMARY KEY,
    sequence INTEGER NOT NULL DEFAULT 0 CHECK(sequence >= 0 AND sequence <= 9007199254740991)
);`

const nextSequenceSQL = `UPDATE remoteconnect_sequences SET sequence = sequence + 1
WHERE host_id = ? AND sequence < 9007199254740991 RETURNING sequence`

// SQLiteSequences uses the host's database/sql connection and SQLite driver.
// It does not open a database, manage migrations, or register a missing key.
type SQLiteSequences struct {
	db *sql.DB
}

func NewSQLiteSequences(db *sql.DB) (*SQLiteSequences, error) {
	if db == nil {
		return nil, errors.New("sequence database is required")
	}
	return &SQLiteSequences{db: db}, nil
}

func validHostID(id string) bool {
	if len(id) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(id)
	return err == nil && len(raw) == 32
}

// RegisterNewIdentity is called only by an authorized enrollment transaction
// for a newly generated key. An existing row is never overwritten. The caller
// must not re-register a previously enrolled key after database loss.
func (s *SQLiteSequences) RegisterNewIdentity(ctx context.Context, hostID string) error {
	if !validHostID(hostID) {
		return ErrIdentity
	}
	_, err := s.db.ExecContext(ctx, "INSERT INTO remoteconnect_sequences(host_id) VALUES (?)", hostID)
	if err != nil {
		return errors.New("register sequence identity")
	}
	return nil
}

// NextSequence advances in one SQLite statement. A missing or exhausted row
// fails closed; it cannot silently recreate the high-water mark. The host must
// use durable SQLite settings and avoid restoring an old snapshot independently
// of the enrolled key. A restored stale counter is also rejected by the Registry.
func (s *SQLiteSequences) NextSequence(ctx context.Context, hostID string) (uint64, error) {
	if !validHostID(hostID) {
		return 0, ErrIdentity
	}
	var seq uint64
	if err := s.db.QueryRowContext(ctx, nextSequenceSQL, hostID).Scan(&seq); err != nil {
		return 0, errors.New("advance durable endpoint sequence")
	}
	if seq == 0 || seq > (1<<53)-1 {
		return 0, ErrSequence
	}
	return seq, nil
}

var _ SequenceAllocator = (*SQLiteSequences)(nil)
