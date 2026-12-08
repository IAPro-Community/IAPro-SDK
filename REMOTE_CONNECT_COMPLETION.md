# Remote Connect completion — 2026-12-07

Status: **NO-GO**. This is an implementation checkpoint on PR #34, not a production approval. Existing PRs #35 and #37 remain separate review gates.

## Exact baselines
- SDK main: 410d26a9e3a9bce35abef1854faa1c31bbecb7ce (PR #38 merged; #41 follow-up open).
- SDK protocol candidate before this change: 8ebd1051ca2e7af6f325d4a740c17b6fc0383bb6 (PR #34).
- SDK UI candidate: fde263eb1ef1115c178a46dd47022503ced2e759 (PR #35).
- SDK audit: 2c072e435039fe63d25af3bf6fb58844c7b96ff9 (PR #37).
- Nexus release/v1.0.0: 492534d3c6ade6fe5134c2aaa1ce271ed4909a61. SDK pin 09f043af536e, no local replace observed in the manifest.
- Calango untouched; integration deferred until Nexus homologation.

## Concrete transport candidate / ADR (proposed; independent review required)
Use github.com/coder/websocket v1.8.14, already pinned in Nexus go.mod/go.sum, only in remoteconnect/wsadapter. Context-aware I/O, RFC 6455 implementation, binary-only messages, compression off, exact configured Origin and subprotocol, per-message bound before read, smaller selector bound, bounded writes and immediate close. Keep the core SessionGate, BinaryStream and inner TLS independent of this dependency; WASM entrypoint does not import the server adapter. No copied implementation from Nexus. Gorilla was considered; its deadline-driven API would require more cancellation wiring. Do not use websocket.NetConn because the existing BinaryStream owns the explicit framing contract. Dependency exception is proposed for this adapter only; CI and independent security/license review required before merge. Upstream: https://github.com/coder/websocket/tree/v1.8.14 (ISC license). Checksums originate from the existing Nexus go.sum; verify against Go checksum database in CI. No manual RFC 6455 implementation.

## Partial source inventory
| Nexus path / responsibility | Canonical SDK | Classification / action |
|---|---|---|
| internal/control/web/tunnel.go | tunnel process lifecycle host port; SDK Publisher/SessionGate | PARTIAL; preserve product lifecycle and compare integration before removal |
| internal/control/web/handlers_tunnel.go | SDK transport and discovery; Nexus API authorization | ADAPTER/PARTIAL; inspect symbols and call sites |
| internal/nexus/store/remoteconnect.go and migrations 0043/0044 | SDK sequence/grant contracts; host SQLite | ADAPTER candidate; retain DB ownership and prove real driver parity |
| internal/core/security/remoteconnect_vault_windows.go | host secure vault port | PRODUCT_SPECIFIC adapter; Linux/macOS vault acceptance still needed |
| SDK PR #34 resume_handler.go | SessionGate PairingAndResumeHandler | existing boundary; concrete native transport now proposed |
| SDK PR #35 React/UI | @iapro/sdk-react | adoption pending; prove component, i18n, packaging and actual product UX parity |

This is not the full symbol-level matrix required by #36. No consumer deletion authorized.

## Evidence and remaining gates
- Tree and source inspection via GitHub; direct sandbox git checkout blocked by DNS. New loopback WebSocket tests committed, NOT executed locally. Run exact-head CI including race, Go 1.23/1.25, formatting and consumer pin; add real authenticated browser/WASM E2E and real durable store/Cloudflare tests.
- Review and reconcile #34 and #35 with current main; no force push, no merge before independent review.
- Confirm #37 full parity and #41 regression resolution. Publish immutable Go and React artifacts only after all gates.
- Quick Tunnel is testing-only, 200 in-flight requests, no SSE (https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/). Current endpoint policy is explicitly trycloudflare.com; production named tunnel needs reviewed explicit trusted hostname policy, provisioning and compatibility tests, not a broad allowlist. Registry remains control plane, not a data relay.
- Verify live Worker custom domains, D1, bindings, migrations and usage. No deployment, credentials or resource changes in this checkpoint.
- Product operation protocol, actual persistence/recovery, secure revocation, PWA browser interoperability, consumer cleanup and native release tests remain unverified. No public activation or permanent parallel runtime.

## Verification after the native transport commit

Commit fd69c970744039ff923d00f72517704b6cc76eac: 18/18 hosted jobs passed (push CI 47841700758, PR CI 47841715600, registry/WASM 47841715699). This proves the existing automated checks including new real loopback WebSocket tests on Linux/Windows/macOS; it does not prove the full product browser-to-host operation path. A follow-up integration test now exercises the real WebSocket, inner TLS, session admission, one authorized operation and active revocation using synthetic host port fixtures; this is not persistent storage or browser E2E. Await exact-head rerun.

Cloudflare read-only audit: the shared project account contains both named Workers, both requested D1 databases, matching independent DB bindings, APP_ORIGIN and LIMITER bindings, and hosts/device_grants/d1_migrations tables. Configured origins: https://connect.nexus.iapro.club and https://connect.calango.iapro.club. No assets binding reported, custom domain listing denied (403), no matching Worker Routes reported and public URL checks were inconclusive. These are configuration observations only, not proof of deployment or reachability. No infrastructure was changed. Verify launcher packaging/deployment and permission to list custom domains before activation.

Preliminary capacity model (not a bill): 96 presence refreshes per always-online host/day, plus four discovery requests per host/day = 100 Worker invocations/day per host, excluding retries, enrollment, withdrawal, grants and assets. For 10/100/1,000/10,000 hosts: 1,000/10,000/100,000/1,000,000 requests/day and at least 960/9,600/96,000/960,000 row updates/day, before index writes. Free-tier nominal allowances are 100,000 Worker requests and 100,000 D1 rows written per day shared with other account usage; 1,000 continuously online hosts is already at the request boundary. At 10,000 hosts, 30 million monthly requests in this scenario imply approximately USD 11/month in Workers base and request charges at USD 5 + USD 0.30 per million beyond 10 million, excluding CPU, D1 storage and reads/writes beyond paid allowances, assets and tunnel provisioning. Recalculate with observed usage and current official pricing; do not purchase anything.

## Consolidation follow-up

- SDK #34 reconciled with main 410d26a at d9fff733. Registry/WASM 47842525240 succeeded; CI 47842525557 failed only on Windows gitops TestBranchPlansRealRepository (line 55, attach worktree; error outcome uncertain/unavailable). Remoteconnect and wsadapter packages passed on Windows. Exact cause of Git failure is not proven because the original read wrapper discarded the subprocess cause. The five-second query budget was also used for checkout mutations, so the candidate gives switch/create/attach/remove checkout operations a bounded 60-second budget, matching existing sync policy, preserving shorter caller deadlines and fail-closed uncertain results. No automatic retry, force, test skip or permission changes. Regression checks deadline policy; rerun required.
- Merged frontend PR #35 head f9e16da into backend candidate at 598c1e8 after verifying no overlapping tree changes against main. Separate PR #35 is retained for review; combined candidate is not a released SDK. PR #35 CI 47842651615 and #37 audit CI 47842672052 succeeded. #41 provider fix CI 47814106468 succeeded but remains an independent draft. #34 CodeQL's three previous review threads resolved; no independent approval yet.

The combined candidate now builds the launcher from its own `ui/react` checkout and tests `./remoteconnect/...` in the dedicated native matrix, including the actual WebSocket adapter. Removed the historical sibling-PR checkout pin; all launcher assets derive from one source SHA. Await CI and independent review; no publication.

## Operation transport candidate

Source inspection of Nexus handlers_tunnel.go, remote_presence.go and handlers_devices.go at 492534d3 confirmed existing product routes and host-only device management. The SDK now provides a bounded length-prefixed JSON request/response slice on an admitted channel. An immutable exact operation/scope allowlist dispatches only short host-owned effects through WithAuthorized; no arbitrary URL, file, shell or HTTP forwarding. Strict envelopes, sequential IDs, 64 KiB cap, deadlines, no automatic retries, sanitized outcomes. Native integration test exercises the real WebSocket/TLS/admission stack with allowed, denied, unknown and revoked operations. This is deliberately not a streaming/event implementation, browser bridge, complete Nexus API adapter, or proof of host persistence. The product must validate nested payload schemas and its own authorization/idempotency. No consumer changes.

The WASM candidate now creates the bounded OperationClient only after authenticated admission and exports request(id, name, payloadJSON), not raw socket access. The stable-origin loader and browser peer expose the scoped operation call and never retry it automatically. Browser-peer tests cover missing admission and invalid names; actual browser-to-native operation E2E remains required. No product-specific capabilities are registered by the SDK.

## Browser-to-native candidate

The Chromium job now builds a loopback-only native Go test host, uses real WSS and actual browser WebCrypto/IndexedDB/WASM, compares both TLS-derived codes before synthetic owner approval, reloads the browser retaining its key, rotates the endpoint, executes an allowlisted read, denies a higher-scope mutation and tests immediate host revocation against stale discovery. The registry and host vault/ledger are synthetic fixtures, not live D1 or production host persistence. No fixture credentials or binary are distributed. Await exact-head CI; real Cloudflare, host SQLite/OS vault, Nexus UI/API adoption and physical mobile tests remain gates.

## Host lifecycle composition

HostRuntime centralizes the existing Publisher, SessionGate, OperationRouter and DiscoveryReconciler. Only a confirmed signed presence record installs or refreshes the gate. Deactivation closes admission before asynchronous withdrawal; ambiguous revoke/refresh errors block the instance. A global 60/minute stream-attempt cap supplements existing pre-auth concurrency limits; tune with measured production abuse/availability evidence. This is not a generic proxy. Explicit local approval, product operation registration, transport ownership and vault remain consumer responsibilities. Candidate CI required.

## Owner approval contract

OwnerApprovalQueue is a reusable local-owner callback. Pending comparisons expose a minimal DTO only; decisions bind the exact offer, device, scope and comparison code, and require an explicit owner action. The consumer still owns local authentication and CSRF. Cancellation, expiry and a single consumed decision prevent stale consent. OwnerDevices projects the active SQLite ledger without exposing reader digests. HostRuntime.CancelPairingOffer cancels the gate's pending channel. Candidate tests and product HTTP/UI wiring remain required.

The shared OwnerHandler exposes exact state/offer/decision/cancel/revoke routes, bounded strict JSON, no cache, and an explicit QR-only secret response. Consumers MUST mount it behind local owner authentication and CSRF; it is not itself authentication. Offline revocation persists through the same ledger while holding the lifecycle mutex, with registry propagation deferred until reconciliation. Neither a queued decision nor local revocation claims remote registry success.

## Shared owner UI

The owner API now reports actual pairing readiness and returns explicit JSON for decision acceptance (not enrollment). The shared React owner panel uses a bounded read-only polling loop and an injected authenticated JSON transport; it reuses the SDK QR, device list and pairing components. Owner approval requires entering the code from the other device and a local label. No automatic mutation retry, external QR service, or persistent invitation secret. Candidate consumer verification and production package publication remain required.

## Owner decision reconciliation

The shared owner panel now keeps a submitted decision tied to its exact device and scope until the durable ledger reports that grant. Queue disappearance or a failed refresh is not enrollment confirmation; expiry without proof is presented as ambiguous. Concurrent approval is disabled while a decision is unconfirmed. Added regression coverage for empty queue, unrelated grant, wrong scope, read failure, expiry and confirmation. The candidate package still requires independent review and immutable consumer promotion.
