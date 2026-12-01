# Remote Connect v1 — incremental discovery foundation

Tracking: IAPro-SDK #24; Nexus pilot https://github.com/IAPro-Community/nexus/issues/246. Calango adoption is out of scope until verified. This package is not an access server or a working pairing implementation.

## Wire contract

- HostID: unpadded base64url SHA-256 of raw 32-byte Ed25519 public key. A friendly machine name is a separate host-owned label.
- URL: exact canonical HTTPS origin with one lower-case DNS label under trycloudflare.com; no path, query, fragment, credentials or port.
- Version: 1. Sequence: positive JSON-safe integer, persist monotonically across restarts. IssuedAt/ExpiresAt: UTC Unix seconds; TTL <=20 min, clock skew <=30 seconds.
- Signature: unpadded base64url Ed25519 signature of the ASCII bytes (LF after every line, including last):
  1. iapro.remoteconnect.endpoint.v1
  2. host_id
  3. url
  4. sequence in decimal
  5. issued_at in decimal
  6. expires_at in decimal
- Registry enrollment binds a key to a principal and limits registrations. Registry verifies signatures and atomically updates the endpoint and monotonic high-water mark only on advance. Expiration or explicit offline must not reset that mark. Deletion/re-enrollment and rotation need explicit authorized handling; do not allow an unauthenticated caller to replace a key.
- Resolve is authenticated and scoped to an approved host/device grant. A valid signed record is not an access grant; no anonymous directory or proxy.

## Presence lifecycle

Withdrawal wire format uses `iapro.remoteconnect.withdrawal.v1` followed by host ID, sequence, issued_at and expires_at, each terminated by LF. There is no URL field. The Registry clears the URL and advances the same high-water mark in a single atomic write. A delayed publication or old withdrawal cannot overwrite a newer generation. `Publisher.Run` requires a ready tunnel, an enrolled identity and a durable allocator; refreshes every 15 min and retries failures after 1 min; on cancellation it attempts a signed withdrawal in a bounded 15-second context. The host must cancel and wait before starting a replacement generation and enforce single ownership across processes. `SQLiteSequences` uses an existing host SQLite connection, explicit schema and new-key registration; it will not silently reset a missing counter. Real SQLite driver acceptance belongs in the host. A crashed host or network partition can leave presence stale until record expiration. This is not session revocation.

## Durable device grants

`SQLiteDeviceGrants` persists host-scoped device public keys, immutable discovery-token digests, product-owned scope labels and permanent local revocation tombstones. It uses the host database and does not hold raw tokens, session credentials or private keys. The host must verify possession and obtain explicit local consent before enrollment, serialize enrollment and session issuance with revocation, validate allowed scopes, and close affected live sessions on revoke. Re-pairing requires a fresh key and reader token. Local revocation comes first; `PendingRegistryRevocations` and `AcknowledgeRegistryRevocation` allow authenticated discovery revocation to be retried after a crash or outage. These APIs do not implement the retry worker, proof-of-possession exchange or session issuance. The cap is 256 grant records per host including revoked records; administrative recovery/rotation is required at exhaustion. The host must test with its actual SQLite driver and protect the local database against unauthorized access.

## Pilot integration gates

1. Nexus keeps cloudflared process lifecycle and existing AuthManager. No auto-start or remote exposure without explicit host opt-in. Announce only a ready tunnel; refresh at most every 15 min with jitter (20 min TTL), update on URL rotation, and expire/withdraw on stop. Presence is last-known, not real-time proof of reachability.
2. One-time local QR/code enrollment, host confirmation, pinned identity, durable OS-protected keys, scoped grants and immediate host-side revocation. Use existing session authorization and short-lived tokens. No private key/session token in URL, Registry or telemetry.
3. Browser uses a stable origin for the launcher, not a persistent cookie on trycloudflare.com. Reuse existing Nexus UI and security boundaries; no broad CORS wildcard or automatic credential transfer to an unverified origin. Before enabling unattended reconnection, separately review a standard authenticated channel/session-bound proof protocol against relay and confused-deputy attacks. Signed metadata alone does NOT prove peer possession or protect application traffic end-to-end. No novel crypto protocol shipped in this package.
4. Re-resolve on reconnect with bounded backoff; reject stale or rolled-back records, preserve runtime sessions without replaying actions. Revocation blocks new sessions and terminates affected live sessions; host is authoritative even if registry unavailable.
5. Registry Worker+D1 and stable launcher proposed at connect.nexus.iapro.club; no deployment yet, no traffic proxy, no billing changes. Rate-limit and bound enrollment, reads, writes, key rotation and cleanup. Validate actual account-wide quotas and cross-origin/browser behavior before enabling pilot. Quick Tunnel is test-only, no SLA; abstraction must allow later named tunnel transport.
6. Tests: Go/race/vet/gofmt, cross-language golden vectors, ACL, atomic replay prevention, expiry, key rotation, revoke while connected, restart and URL change on physical devices, CPU/RAM/traffic measurements. CI and independent security review before enabling feature or claiming completion.

Original implementation uses Go standard library only. No third-party source copied. Keep Nexus/Calango policies, state and releases separate.
