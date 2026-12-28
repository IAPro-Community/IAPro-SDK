# Nexus / SDK parity — initial evidence
Gate #36. 2026-12-02. NOT a complete audit. Nexus release/v1.0.0 read-only; SDK main docs and candidate PRs #34/#35. Blob hashes below identify inspected files, not a complete tree snapshot.
| Nexus path | Blob SHA | Candidate classification | SDK target / next evidence |
|---|---|---|---|
| internal/app/busy_failover.go | 95316dffd3c21961ccbc37472e72d4e51c2165af | PARTIAL candidate | providers/routing: compare selection, refresh, fallback and launch boundaries |
| internal/control/handoff/account.go | fab70a0b9aa4e3b8c0089ceb544be65a5ad806bb | PARTIAL candidate | routing: compare HandoffState, rollback and continuity semantics |
| internal/nexus/runtime_routing.go | 8cc0f1b3fb1e6fefa5fe2e100993708307d3d5b6 | PARTIAL candidate | routing: compare ResolveTaskModel/ResolveRuntimeRouting; preserve mission policy |
| internal/nexus/hud_projection.go | 79212d46aa652a0fe2100407c82272b222e599b9 | PARTIAL candidate | hud/capacity/cost: compare DTOs, buildHUDProviders, chooseHUDPrimary |
| internal/nexus/runner/coordination.go | 9390a236ff93f5ac88d56c325ff0d93e117b12ec | ADAPTER/PARTIAL candidate | coordination: aliases confirmed; compare validation and limits, retain MissionRunner |
| internal/profile/account.go | cc0b3302d755d1e25b26a967a28ef490a33f1163 | ADAPTER candidate | providers: compare identity verification and cancellation |
Nexus go.mod pins SDK v0.0.0-20261202160529-0c1c07a29dec; existing gorilla/websocket direct and coder/websocket indirect dependencies are evidence for ADR evaluation, not permission to add either to SDK. remote_presence.go delegates to SDK Publisher but serializes generations locally; compare host lifecycle contract. handlers_devices.go retains host-only authorization; do not remove without equivalent boundary.
## Remaining work
- [ ] Pin full source trees and relevant open PR heads; enumerate tracked files, Go/TS symbols, build tags, generated assets, imports and call sites.
- [ ] Compare exact SDK implementations and original tests per symbol; record canonical destination and semantic differences.
- [ ] Cover all domains including Git/worktree, MCP, UI, cost, provider adapters and remote transport; no unclassified in-scope symbols.
- [ ] Record provenance, test evidence, migration/removal plan and exceptions.
- [ ] Run native CI, static analysis, clone detection and independent review.
- [ ] After authorized consumer integration, prove residual cleanup and regression.
Connector code search covers default branch, not necessarily release branch; full inventory requires exact checkout or equivalent tree enumeration. No deletion authorized by this initial sample.

## Frontend and capacity follow-up
- Nexus release web/package.json blob f6b741e5d895a31cf8faf2ac1ab02272ff25a37a: React 19, Bun 1.3.9, no @iapro/sdk-react dependency. SDK main UI exports ProviderCard, CostPanel, AIControl, HUD and controlled ProviderManager; package private, React 18/19 peer. Adoption gap confirmed at manifest level, not proof of identical UI. Need inventory of actual components, i18n, CSS tokens, action contracts and visual/E2E parity. Publish or pack immutable reviewed artifact; no source copy into Nexus. Preserve Nexus mission-specific composition and accessibility.
- capacitymonitor/state.go blob 4cd293f13a0095ff1af512b884296d5c6c442eea: EvaluateTransition is already a thin SDK delegation, not duplicate implementation. DeriveFingerprint and ResetCycleKey remain local; compare canonical SDK semantics before moving.
- capacitymonitor/scheduler.go blob c2d2968b8a1b3176206d9e7fef2dd7c85d7850a2: pure DetermineCollectionInterval candidate for SDK; compare existing scheduler API and tests before extraction. Host retains polling orchestration.
- PR #34 remote-registry run 46978414434 all six jobs green, including launcher-composition; CI run 46978414210 all six green. PR #35 CI 46965359230 all six green. This is not full remote E2E or independent review.

## Revalidation 2026-12-03
Supersedes earlier capacity findings: release state.go blob fd9b9d91202d43aa6c8b5366859a08951353143f delegates all three functions (EvaluateTransition, DeriveFingerprint, ResetCycleKey); scheduler.go blob 5109b2279ffc0273434defa07c10d277d8413398 delegates DetermineCollectionInterval. These are adapters, not competing algorithms. Nexus go.mod blob cb74dd2efb9b89acbc2510194514014bc59676c3 pins 09f043af536e6a1aeb4905a2ffce2c32d2f2fa3e, open SDK PR #38. Compare against main 4b89bf2e4a2b79ed51836c1fa81300cfaa25aac2: divergent (main 13 ahead, pin 2 ahead); reconcile #38 with main before repin, retain gitops changes. No duplicate implementation of pacing needed. Nexus web/package.json unchanged; React consumption gap persists.
Coordination: Nexus blob 9390a236ff93f5ac88d56c325ff0d93e117b12ec performs local placeholder rejection after SDK structural validation. Ported exact policy to opt-in SDK ValidateConcreteRequest in existing PR #21, commit f3909438031abe3ecc0f50661cade5c2851b5d36 including tests and provenance; structural API remains unchanged. After CI/review and immutable main pin, replace Nexus wrapper body with SDK ValidateConcreteRequest and remove isCoordinationTemplatePlaceholder if no other uses. Keep MissionRunner authorization and persistence local. No consumer changes yet. Tests written, CI not verified at time of recording.

## Reconciliation and frontend candidate
- SDK #39 merged main 4b89bf2e4a2b79ed51836c1fa81300cfaa25aac2 into #38 at 1252237dd590f37ecf489c4af6cda73d878f9cb2. Compare shows ahead 3, behind 0; original parity change list retained, no overlapping paths with main side. New exact-head CI required; no merge to main yet.
- #21 exact head f3909438031abe3ecc0f50661cade5c2851b5d36 CI 47168503990 success; independent review pending.
- #35 added isolated installed tarball smoke (React 19, ESM, SSR, NodeNext declarations) and private CI artifact with commit and SHA256; no registry publish. Added getProfileActionKinds headless UI rules and shared types, consumed by ProviderManager; host can preserve custom UX without duplicating visibility policy, host still authorizes actions. New tests and exact-head CI pending. No Nexus edits or release claims.
