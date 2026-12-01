-- Registry credentials are SHA-256 digests of distinct random 32-byte tokens.
-- Never store the host session credential or a private key here.
CREATE TABLE hosts (
    host_id TEXT PRIMARY KEY CHECK(length(host_id) = 43),
    public_key TEXT NOT NULL CHECK(length(public_key) = 43),
    publisher_hash TEXT NOT NULL UNIQUE CHECK(length(publisher_hash) = 43),
    enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0, 1)),
    sequence INTEGER NOT NULL DEFAULT 0 CHECK(sequence >= 0 AND sequence <= 9007199254740991),
    expires_at INTEGER NOT NULL DEFAULT 0,
    endpoint_json TEXT
);

CREATE TABLE device_grants (
    host_id TEXT NOT NULL REFERENCES hosts(host_id) ON DELETE RESTRICT,
    reader_hash TEXT NOT NULL CHECK(length(reader_hash) = 43),
    enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0, 1)),
    PRIMARY KEY(host_id, reader_hash)
);

-- Do not delete host rows or reset their high-water mark on disconnect,
-- revocation or expiration. Rotation requires a new explicitly enrolled key.
