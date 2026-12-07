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
