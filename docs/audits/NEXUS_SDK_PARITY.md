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
