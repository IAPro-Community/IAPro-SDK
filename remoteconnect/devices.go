package remoteconnect

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const MaxDeviceGrants = 256

// DeviceGrantSchema belongs to the host's existing SQLite migration system.
// Retain revoked rows: neither a device key nor a reader digest may be reused
// to silently restore a previously revoked grant.
const DeviceGrantSchema = `CREATE TABLE IF NOT EXISTS remoteconnect_device_grants (
    host_id TEXT NOT NULL,
    device_id TEXT NOT NULL,
    public_key TEXT NOT NULL,
    reader_hash TEXT NOT NULL,
    scope TEXT NOT NULL,
    label TEXT NOT NULL,
    created_at INTEGER NOT NULL CHECK(created_at > 0),
    revoked_at INTEGER NOT NULL DEFAULT 0 CHECK(revoked_at >= 0),
    registry_revoked INTEGER NOT NULL DEFAULT 0 CHECK(registry_revoked IN (0, 1)),
    PRIMARY KEY(host_id, device_id),
    UNIQUE(host_id, reader_hash)
);`

var (
	ErrDeviceGrant = errors.New("invalid, unknown or revoked device grant")
	deviceScope    = regexp.MustCompile(`^[a-z][a-z0-9_.:-]{0,63}$`)
)

// DeviceGrant contains public identification and a discovery credential digest,
// never a private key, bearer session or raw discovery credential. Scope is a
// host-owned permission label, not a capability granted by the SDK.
type DeviceGrant struct {
	HostID          string
	DeviceID        string
	PublicKey       string
	ReaderHash      string
	Scope           string
	Label           string
	CreatedAt       int64
	RevokedAt       int64
	RegistryRevoked bool
}

// DeviceID is bound to the host identity, so a device's identifiers do not
// automatically correlate across independent host enrollments.
func DeviceID(hostID string, key ed25519.PublicKey) (string, error) {
	if !validHostID(hostID) || len(key) != ed25519.PublicKeySize {
		return "", ErrIdentity
	}
	hash := sha256.New()
	_, _ = hash.Write([]byte("iapro.remoteconnect.device-id.v1\n" + hostID + "\n"))
	_, _ = hash.Write(key)
	return base64.RawURLEncoding.EncodeToString(hash.Sum(nil)), nil
}

// NewDeviceGrant is called after explicit local approval and proof of
// possession of a newly enrolled device key. This constructor is not that
// proof; the host must independently enforce both before calling Enroll.
func NewDeviceGrant(hostID string, key ed25519.PublicKey, readerHash, scope, label string, now time.Time) (DeviceGrant, error) {
	id, err := DeviceID(hostID, key)
	if err != nil {
		return DeviceGrant{}, err
	}
	g := DeviceGrant{HostID: hostID, DeviceID: id, PublicKey: base64.RawURLEncoding.EncodeToString(key),
		ReaderHash: readerHash, Scope: scope, Label: strings.TrimSpace(label), CreatedAt: now.Unix()}
	if err := g.validate(); err != nil {
		return DeviceGrant{}, err
	}
	return g, nil
}

func (g DeviceGrant) validate() error {
	if !validHostID(g.ReaderHash) || !deviceScope.MatchString(g.Scope) ||
		g.Label == "" || len(g.Label) > 128 || !utf8.ValidString(g.Label) ||
		strings.IndexFunc(g.Label, unicode.IsControl) >= 0 ||
		g.CreatedAt <= 0 || g.RevokedAt < 0 || (g.RegistryRevoked && g.RevokedAt == 0) {
		return ErrDeviceGrant
	}
	key, err := base64.RawURLEncoding.Strict().DecodeString(g.PublicKey)
	if err != nil {
		return ErrDeviceGrant
	}
	id, err := DeviceID(g.HostID, ed25519.PublicKey(key))
	if err != nil || id != g.DeviceID {
		return ErrDeviceGrant
	}
	return nil
}

// SQLiteDeviceGrants persists authorization metadata using an existing host
// database. It does not open an independent DB or grant product sessions.
type SQLiteDeviceGrants struct {
	db *sql.DB
}

func NewSQLiteDeviceGrants(db *sql.DB) (*SQLiteDeviceGrants, error) {
	if db == nil {
		return nil, errors.New("device grant database is required")
	}
	return &SQLiteDeviceGrants{db: db}, nil
}

// Enroll creates an immutable grant. No upsert: a new pairing after revocation
// needs a fresh public key and reader token. The ledger cap includes tombstones.
func (s *SQLiteDeviceGrants) Enroll(ctx context.Context, g DeviceGrant) error {
	if err := g.validate(); err != nil || g.RevokedAt != 0 || g.RegistryRevoked {
		return ErrDeviceGrant
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO remoteconnect_device_grants
		(host_id, device_id, public_key, reader_hash, scope, label, created_at)
		SELECT ?, ?, ?, ?, ?, ?, ? WHERE
		(SELECT COUNT(*) FROM remoteconnect_device_grants WHERE host_id = ?) < ?`,
		g.HostID, g.DeviceID, g.PublicKey, g.ReaderHash, g.Scope, g.Label, g.CreatedAt, g.HostID, MaxDeviceGrants)
	if err != nil {
		return ErrDeviceGrant
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return ErrDeviceGrant
	}
	return nil
}

const grantColumns = "host_id, device_id, public_key, reader_hash, scope, label, created_at, revoked_at, registry_revoked"

type grantScanner interface {
	Scan(...any) error
}

func scanGrant(row grantScanner) (DeviceGrant, error) {
	var g DeviceGrant
	if err := row.Scan(&g.HostID, &g.DeviceID, &g.PublicKey, &g.ReaderHash, &g.Scope, &g.Label,
		&g.CreatedAt, &g.RevokedAt, &g.RegistryRevoked); err != nil {
		return DeviceGrant{}, ErrDeviceGrant
	}
	if err := g.validate(); err != nil {
		return DeviceGrant{}, err
	}
	return g, nil
}

// Active is only a lookup. A caller must prove key possession and enforce
// revocation atomically with session issuance at the host authorization boundary.
func (s *SQLiteDeviceGrants) Active(ctx context.Context, hostID, deviceID string) (DeviceGrant, error) {
	if !validHostID(hostID) || !validHostID(deviceID) {
		return DeviceGrant{}, ErrDeviceGrant
	}
	return scanGrant(s.db.QueryRowContext(ctx, "SELECT "+grantColumns+
		" FROM remoteconnect_device_grants WHERE host_id = ? AND device_id = ? AND revoked_at = 0", hostID, deviceID))
}

// Revoke marks the local grant revoked before the caller contacts the registry.
// It is idempotent and never clears registry_revoked on an already-revoked row.
// The product must revoke live sessions within its own authorization boundary.
func (s *SQLiteDeviceGrants) Revoke(ctx context.Context, hostID, deviceID string, now time.Time) (DeviceGrant, error) {
	if !validHostID(hostID) || !validHostID(deviceID) || now.Unix() <= 0 {
		return DeviceGrant{}, ErrDeviceGrant
	}
	return scanGrant(s.db.QueryRowContext(ctx, `UPDATE remoteconnect_device_grants
		SET revoked_at = CASE WHEN revoked_at = 0 THEN ? ELSE revoked_at END
		WHERE host_id = ? AND device_id = ? RETURNING `+grantColumns, now.Unix(), hostID, deviceID))
}

// PendingRegistryRevocations allows the host to retry discovery revocation
// after a crash or network outage, without storing bearer credentials.
func (s *SQLiteDeviceGrants) PendingRegistryRevocations(ctx context.Context, hostID string) ([]DeviceGrant, error) {
	if !validHostID(hostID) {
		return nil, ErrDeviceGrant
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+grantColumns+
		" FROM remoteconnect_device_grants WHERE host_id = ? AND revoked_at > 0 AND registry_revoked = 0 ORDER BY revoked_at, device_id LIMIT ?",
		hostID, MaxDeviceGrants)
	if err != nil {
		return nil, ErrDeviceGrant
	}
	defer rows.Close()
	var grants []DeviceGrant
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		grants = append(grants, g)
	}
	if err := rows.Err(); err != nil {
		return nil, ErrDeviceGrant
	}
	return grants, nil
}

// AcknowledgeRegistryRevocation is called only after a successful authenticated
// registry revoke. Match the immutable reader digest and never reactivate a row.
func (s *SQLiteDeviceGrants) AcknowledgeRegistryRevocation(ctx context.Context, hostID, deviceID, readerHash string) error {
	if !validHostID(hostID) || !validHostID(deviceID) || !validHostID(readerHash) {
		return ErrDeviceGrant
	}
	result, err := s.db.ExecContext(ctx, `UPDATE remoteconnect_device_grants SET registry_revoked = 1
		WHERE host_id = ? AND device_id = ? AND reader_hash = ? AND revoked_at > 0`, hostID, deviceID, readerHash)
	if err != nil {
		return ErrDeviceGrant
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return ErrDeviceGrant
	}
	return nil
}

// ActiveDiscoveryPage enumerates immutable, locally approved grants in a
// stable order. The caller owns a cursor; repeating a page after restart is
// safe because registry allow is idempotent. Revoked rows are never returned.
func (s *SQLiteDeviceGrants) ActiveDiscoveryPage(ctx context.Context, hostID, after string, limit int) ([]DeviceGrant, error) {
	if !validHostID(hostID) || (after != "" && !validHostID(after)) || limit < 1 || limit > MaxDeviceGrants {
		return nil, ErrDeviceGrant
	}
	rows, err := s.db.QueryContext(ctx, "SELECT "+grantColumns+
		" FROM remoteconnect_device_grants WHERE host_id = ? AND revoked_at = 0 AND device_id > ? ORDER BY device_id LIMIT ?",
		hostID, after, limit)
	if err != nil {
		return nil, ErrDeviceGrant
	}
	defer rows.Close()
	var grants []DeviceGrant
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		grants = append(grants, g)
	}
	if rows.Err() != nil {
		return nil, ErrDeviceGrant
	}
	return grants, nil
}
