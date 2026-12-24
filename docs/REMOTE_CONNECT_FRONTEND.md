# Remote Connect — shared frontend and rollout plan

Tracking: IAPro-SDK #24, Nexus #246. Calango adoption follows the same contracts.
The two product deployments remain separate. This design is a candidate, not a production security certification.

## Frontend ownership

| Layer | Shared SDK | Product |
| --- | --- | --- |
| Protocol | Endpoint verification, key possession, replay prevention, key persistence, connection state machine | Trusted configured origin, OS vault, tunnel runtime |
| React UI | Controlled connection status, pairing panel, authorized device list, machine picker, reconnect banner and QR renderer | Design tokens, navigation, translations, settings location, host policy and confirmation |
| Stable launcher | One buildable responsive PWA shell, shared pairing/reconnect controller, accessibility, install flow | Product name, logo, theme, trusted origin and capabilities manifest |
| Remote work UI | Explicit common capability contracts only after parity tests | Existing chat, terminal, workspace, agent orchestration and product-specific screens |

Reuse `@iapro/sdk-react` (private, React 18/19). Do not introduce another design system or copy application screens. Use controlled props and CSS class hooks. No imports from consumer products, no secret-bearing React props, no network effects on render. The first component slice exports `RemoteConnectionStatus`, `RemotePairingPanel`, and `RemoteDeviceList`. The pairing panel retains its slot for consumer-specific presentation. The shared `RemotePairingQRCode` renders a host-issued short-lived stable-origin HTTPS offer using a pinned local QR dependency. The renderer is not an offer generator or authorization mechanism. Labels are supplied by the consumer. The host must validate intents, authorize, handle pending state, and reconcile server read models. A verification code is human-comparison metadata, not authentication on its own.

## Intended user flow

1. Owner explicitly enables remote access in product settings.
2. Owner requests a short-lived pairing offer. The QR opens the configured stable launcher origin; put any one-time bootstrap material in a fragment, remove it immediately, never forward it in referrers or analytics.
3. Launcher generates its own non-extractable device key. Display matching comparison codes derived from an authenticated handshake transcript; owner confirms the device and the exact role locally. Store the host pin and key only under the approved origin and explicit enrollment flow.
4. Host persists grant and synchronizes discovery authorization. The launcher stores the scoped discovery credential securely; no product session token is stored permanently.
5. Launcher resolves a signed endpoint with a pinned key and durable sequence floor. It verifies live host proof and establishes a securely bound connection. The stable origin remains the identity boundary, even when the tunnel rotates.
6. Reconnect without another pairing after a normal URL rotation. Show offline/reconnecting/approval/revoked/unsupported states distinctly. Never silently create a new key after credential loss, silently elevate role, or start a public tunnel.
7. Owner revokes access locally and invalidates live sessions immediately; the registry revocation outbox retries independently. UI shows confirmed state, not optimistic authorization.

## Security and channel decision gate

The existing discovery and mutual proof primitives do not prevent an active relay. Do not issue transferable bearer sessions based on those proofs, redirect a browser with long-lived secrets to an ephemeral URL, or claim E2EE based only on HTTPS through Cloudflare. Evaluate a reviewed authenticated key-agreement / secure-channel protocol with browser-compatible primitives and an explicit origin, endpoint sequence, device key, request purpose and session transcript. Do not invent a cryptographic protocol. Review channel binding, response authenticity, credential distribution, replay/ordering, expiry, rekey, cancellation, revocation and browser/XSS threat model before selecting an implementation. If a signed-request design is selected instead, document which relay/confidentiality properties it does NOT provide; require sender-constrained authorization and verify all privileged requests, not just login. No broad CORS or arbitrary API proxy. No unauthenticated host enrollment. Product API authorization is independent of discovery.

## Incremental delivery

| Gate | Work | Acceptance |
| --- | --- | --- |
| A | Shared React controlled components and typed DTOs | SSR and intent tests, accessible labels, no credentials in props |
| B | Shared browser protocol/key store; real IndexedDB tests | No exportable key, no silent replacement, atomic sequence floor, restart/concurrent tabs, Safari/Chrome/Firefox |
| C | Reviewed secure channel and owner-approved QR flow | Relay, replay, expiry, role escalation and revoked-device tests; signed origin/endpoint proof |
| D | Shared responsive launcher/PWA shell and UI controller | Accessible mobile UX, stable-origin storage, offline shell only; never cache credentials or protected API responses |
| E | Nexus pilot, pin SDK revision and use existing remote API through authorized adapter | Windows real tunnel rotate/reconnect and revoke; no manual tunnel URL; no feature flag; existing local/one-time invite flows unaffected |
| F | Calango develop adapter, same launcher/components, isolated infrastructure | Real parity tests, product permissions, independent release; no copied protocol |
| G | Cross-platform and production gates | Linux/macOS vaults, account abuse controls, CI and independent review, rollback rehearsal, measured free-tier usage |

Deploy one immutable launcher/registry artifact with separate product build configuration and D1 binding. Keep account/database IDs in deployment configuration, not SDK source. Use no new paid service without approval. The two already-provisioned domains are not a reason to activate incomplete onboarding. A future change in styling must not alter protocol or authorization.

## Calango reconciliation — existing product implementation

Calango already has a desktop device-management and QR flow (PR #185, integrated into develop; see #64), local pairing acceptance (#58), and a TypeScript API client under `packages/sdk-ts`. Preserve those routes, UI behavior, scopes (`full`, `approve_only`, `read`), revocation and existing tests. Do not duplicate device management or replace a functioning flow with a mock. Add a versioned adapter for the new persistent remote pairing contract; keep legacy local pairing separate until migration/parity is approved. The existing QR library can be evaluated for reuse behind the shared QR renderer, subject to provenance and license review.

Calango #43 / #65 require an approved transport decision (ADR 0005); this document proposes Cloudflare discovery and the existing Quick Tunnel model as an alternative to evaluate, not a unilateral ADR replacement. Calango #67 specifies native Flutter and #66 already tracks generated Dart client/theme. The shared React launcher is a web/PWA pilot, not cancellation of the native roadmap. Reuse protocol fixtures, OpenAPI and design tokens across Dart if native mobile continues; React UI cannot be directly imported into Flutter. Reconcile the product roadmap and ADR with maintainers before changing the mobile delivery commitment. Nexus remains the initial production pilot. No feature flags or implicit public exposure.

## Shared view controller (candidate)

`createRemoteConnectController(adapter)` is framework-neutral and takes an explicit host read/execute adapter. Its immutable snapshots whitelist UI fields, intersect allowed intents with state/target, and never infer CONNECTED from discovery. It serializes user actions, rejects concurrent calls, aborts on disposal, ignores late results and clears stale actionable state after ambiguous errors. It does not retry mutations, start transport, or authorize a device. Adapter cancellation and server-side admission remain mandatory. `RemoteConnectProvider` and `useRemoteConnect` bind it to React via useSyncExternalStore, with a neutral server snapshot and no effects on render. The host owns controller lifecycle and explicit refresh; connection/reconnection protocol and PWA still require secure-channel implementation. Five standalone Node 22 controller tests passed on the exact committed module and test blobs; React SSR and full CI remain to be verified.

## Shared QR, machine picker and reconnect presentation (candidate)

`RemotePairingQRCode` uses the npm package qrcode-generator 2.0.4 (MIT, pinned integrity, already in use by the Calango desktop). No Calango source was copied. The SVG is generated locally, with fixed black/white contrast, a four-module quiet zone, and no raw offer text, external links or network requests. It accepts only an explicitly supplied canonical HTTPS launcher-root URL, an exact configured origin, a nonempty fragment, no query, and an unexpired lifetime no greater than five minutes. The host owns the issuance/consumption protocol, authoritative expiry and a ticking clock; never pass session credentials or reader tokens to the renderer. Actual scanner decoding, browser accessibility and package npm CI are still required. Do not replace existing Calango local QR URI until adapter parity and the versioned remote offer contract are approved.

`RemoteMachinePicker` and `RemoteReconnectBanner` use explicit host-projected state. ONLINE is discovery presence only, not an authenticated session. Machine selection is a scoped `SELECT_MACHINE` intent; the controller restricts switches to DISABLED/OFFLINE/ERROR/REVOKED without pending pairing, rejects unknown/current/unauthorized targets, requires the selected ID to match the subsequent read model, and clears stale actionable state on ambiguity. The adapter must ensure that all device/role/connection read models correspond to the selected host, recheck authorization, and reconcile transport termination before switching. Reconnect presentation starts no timers or connection attempts; an authenticated transport lifecycle must implement retry policy separately. Seven standalone Node 22.16.0 controller tests passed (blob 85b43648ba322c4cd2e0625eb3728235398f9b5a; tests 4839a0f6ff4e3431a7526a452d483178d9084922). Full React SSR/QR tests are committed, not yet executed in this environment.

### Security review note

DPoP (RFC 9449, https://www.rfc-editor.org/rfc/rfc9449.html) sender-constrains OAuth tokens but does not itself authenticate HTTP request bodies or protect confidentiality against a TLS-terminating intermediary. It cannot be the sole mechanism for the stated active-relay threat model. A reviewed authenticated channel using standard protocols over the existing transport remains an explicit architecture/security gate; evaluate mature implementations and cross-platform interoperability rather than inventing a record-layer protocol. No session issuance or public activation is implied by UI completion.

### Shared launcher shell

`RemoteConnectLauncher` composes the controlled React components under `RemoteConnectProvider`. Branding and labels are consumer-controlled. Status refresh is an explicit action, stale pairing content is discarded unless its ID matches the current offer, and device management is a host-supplied display preference, never permission. The shell renders no product workspaces or privileged APIs. It is not yet an installable PWA: browser entrypoint, audited pairing/resume adapter, manifest, static-asset deployment, CSP and real mobile tests remain required. The only Service Worker shows notifications and has no fetch handler, so it never caches credentials or authenticated data. SDK #34 is developing the standard TLS 1.3 / WebSocket / WASM channel and remains a separate gate. No consumer or production deployment changes.

### Versioned QR compatibility

The shared QR renderer accepts only the v1 /#rc1= compact fragment, up to 1400 ASCII URL bytes, with the exact stable HTTPS origin and a five-minute expiry ceiling. Increased the nominal SVG size to 360px for denser offers. The SDK protocol PR #34 defines the actual compact array and its cryptographic validation; presentation does not authenticate the QR. Native scanner and responsive layout tests are still required. Earlier full frontend CI passed (46950402185), new QR compatibility tests await fresh CI. No consumer changes.

### Shared mobile launcher build

RemoteMobileLauncher reuses RemoteMachinePicker and RemotePairingPanel; its controller supplies only sanitized machine IDs, enrollment, scope, comparison code and state. It never claims product workspace connectivity from TLS admission. The browser entrypoint mounts React and lazily accesses the protocol assets built from SDK #34; it disposes the controller on pagehide and reloads a restored bfcache page. esbuild 0.28.2 is pinned as a build-only dependency (platform packages and integrity from the existing Calango lock, read-only reference); no consumer edits or Go dependencies. npm run build:launcher produces a local ESM bundle with only two allowed external SDK asset imports and embedded dependency license notices. React CI runs the build in addition to tests/typecheck/package dry-run. SDK #34 composition job pins this candidate to test packaging without merging either PR. Native browser and end-to-end validation remain pending.
