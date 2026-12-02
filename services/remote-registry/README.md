# Remote Registry — Nexus first

This is the discovery control plane, not a traffic proxy. It never grants access to a product API. The SDK verifies the endpoint with the enrolled public key, while the Nexus retains responsibility for authentication and revocation of live sessions.

## Implementation

- PUT /v1/endpoint: authenticated publisher; signed record; atomic sequence advance; bounded expiry.
- POST /v1/withdraw: signed offline record, distinct signing domain, same monotonic counter; atomically clears URL without losing the high-water mark.
- POST /v1/grants: signed allow/revoke with authenticated publisher, independent reader digest and a five-minute operation expiry. Revocation retains a tombstone; a revoked digest cannot be reauthorized. A new pairing must use a new random token. Limit: 256 grant records per host, including revoked records; existing grants remain revocable at the limit. Administrative recovery/key rotation is required when the limit is exhausted.
- GET /v1/endpoint/:host_id: distinct scoped reader credential; checks the grant, host enablement, expiry and signature.
- D1 stores only public keys, hashes of distinct random 32-byte registry tokens, signed endpoint records and grants. No session token or private key.
- Rate-limit binding required. It is approximate and per location, not a global spending cap. Evaluate account quotas, abuse controls and log redaction before deployment.
- Registry access is same-origin for the proposed launcher, with no arbitrary CORS or forwarding.

## Scope and limitations

Host enrollment is currently administrative only. An enrolled host can manage signed reader grants; automatic local owner-confirmed pairing and secure distribution of reader credentials remain unimplemented. There is no anonymous enrollment API. Do not expose this service as a public onboarding flow yet. Automatic enrollment, durable sequence persistence, secure client credential storage, local owner approval, live-peer proof, revocation propagation, integration of offline withdrawal with host shutdown, and Nexus session restoration remain to be integrated. If a host crashes or cannot reach the Registry, stale presence is bounded by record expiry; this does not guarantee immediate offline status. A successful authenticated withdrawal clears discovery immediately. No E2EE claim.

The official Nexus access workflow will replace manual Quick Tunnel URL sharing; the existing cloudflared transport remains internal. No experimental feature flag is planned. Enabling remote access and granting device permissions must still require explicit owner consent. Never silently start a public tunnel or grant controller rights.

## Tests

Node 22.13+: node --test services/remote-registry/test/*.test.mjs from repository root. The test uses real SQLite through node:sqlite with a D1-shaped adapter, not a live D1 service. Go SDK: go test ./remoteconnect -race. Verify deployed Workers/D1 behavior with a disposable isolated environment before public activation.

## Provisioning

wrangler.example.toml is a template, not a deployed configuration. The database id is deliberately invalid; workers.dev and preview URLs are disabled. A unique rate-limit namespace and account owner approval are required. Proposed public launcher origin: https://connect.nexus.iapro.club; not provisioned by this PR. Do not enable a paid service or expose the current incomplete enrollment flow. Validate the free-tier limits on the target account before launch.

Tracking: SDK #24; Nexus https://github.com/IAPro-Community/nexus/issues/246. Calango adoption is a separate later phase.

## Peer possession primitive (candidate)

The shared Go SDK provides `PeerChallenges`, `NewPeerContext`, `VerifyHostChallenge` and `SignDeviceProof`. The host issues a signed challenge from its current verified endpoint; the client verifies with its independently pinned host key and expected context before signing the transcript. The transcript binds the product audience, host and device IDs, canonical tunnel URL, endpoint sequence, pairing/resume purpose, independent client and host nonces and a maximum 60-second lifetime. A bounded process-local store consumes a verified challenge atomically once; restart discards pending challenges. No challenge is a session or discovery credential.

Host integration must enforce one authoritative runtime, request throttling, local owner consent or active device grant, secure key storage, and current tunnel generation. Session admission must recheck role and revocation atomically. A cryptographic transcript alone does not prevent an active relay; never issue a transferable bearer session based on proof alone. Browser interoperability, secure channel/session binding, persistent pairing and live E2E are required before public activation. No changes to registry API or schema in this slice.

The candidate browser implementation lives in `client/peer.mjs` and uses Web Crypto Ed25519, strict base64url, non-extractable private CryptoKeys and an independently pinned endpoint/context. Unsupported browsers fail closed; no plaintext or algorithm downgrade is implemented. Both Go and Node Web Crypto tests use the same deterministic synthetic fixture in `remoteconnect/testdata/peer_v1.json`; the fixture seed is public test data, never an enrollment secret. Persisting keys in IndexedDB, atomic high-water marks, mobile browser tests, trusted launcher UI, transport/channel binding and request authorization still belong to subsequent integration work. A non-extractable key does not protect against malicious scripts running in the launcher origin. No network calls or session issuance are implemented in the browser module.

### Origin-scoped identity store (candidate)

`client/identity-store.mjs` adds an explicit create-only identity API, non-extractable CryptoKey structured-clone persistence, verified public-key consistency on load, and a serialized IndexedDB sequence floor with strict durability. The current record is rechecked in the write transaction; lower sequences and same-sequence conflicting signatures fail closed. A missing or blocked database never causes automatic re-enrollment. Browsers without required Web Crypto/IndexedDB capabilities fail closed. Discovery credential distribution, listing, approved enrollment state and session binding remain separate integration gates.

Native browser conformance harness: serve the repository tree at the **isolated** HTTPS origin `https://remoteconnect.test` (trusted local certificate), then open `/services/remote-registry/test/browser/identity-store.html` and run. Use a disposable browser profile. It exercises real IndexedDB across connections and reopen, key persistence, duplicate creation, concurrent sequence updates and replay/equivocation rejection. Do not deploy the harness with the launcher. The harness is committed but must still run on supported mobile/desktop browsers; Node Web Crypto tests do not establish IndexedDB compatibility.
