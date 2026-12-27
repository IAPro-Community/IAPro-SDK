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

## Revalidation — 2026-12-07 17:30 UTC

- Exact candidate remains PR #34 head `e38612070f4c70c8d86e7b440e24bcc38ba1fd38`, based on main `5a3fa468b7a22f8898519af0feadd89b61c99865`. PR #34 is open, not draft, has no independent approval recorded, and its required checks at workflows 47872150409 and 47872150534 are successful. Checks are evidence for this candidate SHA only.
- PR #35 remains open although its UI commit is included in #34; PR #37 / issue #36 still requires the complete symbol-level Nexus × SDK ownership/parity audit. PR #41 provider follow-up remains open as a separate draft; its last observed hosted checks succeeded, but it is not integrated into main.
- Local `go test ./... -count=1` passed in this exact candidate checkout. This does not substitute for independent code/security review, repository approval policy, or live consumer integration.
- The React package remains `private: true`; no registry publish or immutable React artifact is available. Do not change this packaging gate or publish before license/provenance review and approval.
- Live consumer revalidation on 2026-12-07 found Nexus still on Go pin `v0.0.0-20261207105726-3c28c062b97e`, whose module does not contain the candidate HostRuntime API. Nexus startup does not construct the candidate runtime. `connect.nexus.iapro.club/` and `/health` both returned HTTP 503 `Remote Connect - Setup pending` despite valid TLS.
- The live 503 body is not produced by this candidate Worker's `src/index.mjs`: the checked source returns JSON 404 for `/` and JSON 503 on caught failures. Treat the deployed Worker as source/provenance-unreconciled; its root response is not evidence that these launcher or registry sources are deployed.
- No identity, registry grant, infrastructure, deployment, or Calango resource was changed during this revalidation. No live production pairing or operation was performed.
- Verdict remains **NO-GO**. Preserve #34 and #36 review gates; publish Go/React artifacts only after independent approval, full parity evidence, release integrity/provenance, and successful consuming-product checks.
- The Nexus working tree based on HEAD `ebc0b1a8` contains an initial capability-level parity ledger in `docs/engineering/REMOTE_CONNECT_INTEGRATION.md`; that document is uncommitted and is not present in the immutable `ebc0b1a8` commit. It inventories current route families and canonical product owners, and marks all but `workspace.list` as lacking typed SDK peer operations. It explicitly does not satisfy issue #36's full symbol-by-symbol/UI-consumer audit; keep #36 open.

## React package verification — 2026-12-07

- On exact candidate `e38612070f4c70c8d86e7b440e24bcc38ba1fd38`, `npm ci` in `ui/react` completed from the committed lockfile; npm reported 0 vulnerabilities across 10 audited packages.
- `npm test`: 27/27 passed. `npm run typecheck`: passed. `npm run build:launcher`: passed.
- `node pack-smoke.mjs /tmp/iapro-react-pack-smoke-20261207`: passed against the packed tarball in isolated React 18.2.0 and 19.2.0 consumers, including ESM exports, server rendering, and strict TypeScript NodeNext checks.
- Candidate tarball `iapro-sdk-react-0.1.0.tgz`, SHA-256 `b1541cd6beb8c89337995920feb2c0c08b6709f73647f4689ebad5b8ce903544`; provenance identifies exact source commit above. This is a local smoke artifact only, not a published immutable registry artifact.
- Package manifest still has `private: true`; no registry version, immutable consumer install, or independent package/license/provenance approval exists. Those are still release blockers. No package manifest/lockfile change or publish was made.

## Revalidation — 2026-12-07 19:17 UTC

- Re-fetched SDK refs: main remains `5a3fa468b7a22f8898519af0feadd89b61c99865`; PR #34 remains at hosted head `e38612070f4c70c8d86e7b440e24bcc38ba1fd38`, open and without an independent APPROVED review. PR #35 head `f9e16da9e1df23ab7d13fd14da582674e53eb393` is an ancestor of #34. PR #37 remains draft, #36 is still the open P0 parity issue, and #41 remains draft.
- Exact-head PR workflows remain green: CI `47872150409` and registry/WASM `47872150534`; the latter's `Native Chromium launcher and storage conformance` step passed. Chromium exercised the SDK against a synthetic Registry/native test host and fixture vault/ledger. It does not prove live D1, a distributed Nexus install, OS-vault persistence across a real host restart, or production operation parity.
- Code scanning reports candidate alerts #4 (disabled certificate check), #5 (path injection), and #6 (ReDoS) fixed on the PR ref. Main still has open high alert #1 (`go/incorrect-integer-conversion`) in `classifier/classifier.go`. A local uncommitted candidate patch changes retry parsing to bounded `ParseInt`; `go test ./classifier -run '^TestRetryDurationBounds$' -count=1`, `go test -race ./classifier -count=1`, `go vet ./classifier`, and full `go test ./... -count=1` pass. Hosted CodeQL has not run on this local diff; do not report alert #1 closed.
- This checkout now differs from hosted PR head only by that classifier fix and this evidence document. No commit, push, merge, tag, or package publication was made. React remains `private: true`; the recorded tarball checksum is a local smoke artifact, not an immutable released package.
- Verdict remains **NO-GO**: independent review/approval, hosted scan of the new diff, main consolidation, immutable Go and React release artifacts, production consumer integration, live Registry/domain provenance, full operation parity, real restart/revocation and supported-OS homologation are outstanding.

### Cost scenario reconciliation

The Nexus working-tree integration model supersedes the preliminary 96-publications plus four-discoveries-per-day scenario above; its costing analysis is local and uncommitted on top of Nexus HEAD `ebc0b1a8`. It assumes the SDK's 15-minute publisher and an illustrative single-reader lookup every five minutes: 0.1152/1.152/11.52/115.2 million Worker requests per month for 10/100/1,000/10,000 hosts, respectively. Its indicative Workers Paid estimates are $5.00/$5.00/$5.46/about $41.03 per month under the documented pricing assumptions; D1 estimates remain below Paid read/write allowances. These are scenario estimates, not telemetry or a bill. Registry availability, account plan, actual CPU, row metrics, retries, grant churn, storage and transport bandwidth remain unmeasured; see the Nexus integration document's working-tree version and linked official Cloudflare pricing sources.
- Independent read-only review of the local SDK patch found no classifier behavior defect: digit-only regexes and the signed-range guard preserve the bounded conversion behavior; reviewer ran `go test ./classifier -count=1`. The review caught a documentation provenance overstatement that attributed Nexus's local parity ledger/cost model to committed SHA `ebc0b1a8`; both references now explicitly identify them as uncommitted working-tree evidence based on that SHA. This review is not the required independent APPROVED review on PR #34.
