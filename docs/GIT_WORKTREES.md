# Git & worktree infrastructure

Status: read-only observations and authorized local mutations; not a complete Git manager.

The SDK owns reusable Git observations and future deterministic plans. Nexus and Calango retain workspace authorization, agent lifecycle, runtime coordination, user approvals, persistence, credentials and UI. No editor is in scope. No second orchestrator or required daemon.

## Current API

`gitops.Client` uses a host-supplied context-aware Git command factory. Only authorized absolute working directories may be passed. Status uses porcelain v1 NUL framing (including rename sources), worktree listing uses porcelain NUL framing, and errors must never be presented as clean. Output and execution time are bounded. No remote network requests are implemented. Local mutations require explicit host admission as described below. `SuggestStagedCommit` offers a conservative metadata-only Conventional Commits subject for staged files, without model calls. It does not claim semantic understanding or execute the suggestion.

The host must sanitize Git environment overrides, authorize filesystem identities including linked worktrees, hide subprocess windows when required and treat repository configuration as untrusted. The SDK does not sandbox a repository or confer authority to access a path.

## Follow-up slices

1. SDK: shared status/diff/history, branch refs and discovery; host-owned write leases and stale snapshot guards. Migrate existing host code only after parity.
2. SDK: explicit, typed stage/unstage/commit, branch, worktree creation and safe removal, fetch and sync plans. Destructive or remote operations require host authorization, repository/worktree identity and revalidation.
3. SDK: Smart Commit suggestions (message conventions, staged diff, semantic grouping, issue context), Smart Branch, Smart Sync, conflict preview, optional secret scanning. AI proposals are non-executable data; use existing model adapters via host gateway, no implicit dispatch or secret sharing.
4. SDK: operation journal/recovery contracts, reusable recipe plans, remote PR/MR adapters. Hosts execute via existing orchestration, not a second workflow engine.
5. Nexus: Git and worktree surfaces, agent review and mission links, control center and HUD events. Calango: equivalent host adapter and contextual UX; no duplicated Git engine.
6. Exact-SHA CI, consumer pin/checksums, multiplatform and performance evidence. No claim of parity without integration tests. Read-only operations do not need an AI call.

References for product UX: GitButler, Lazygit, OpenCommit, GitKraken, Graphite and Orca. No third-party source incorporated.

## Second slice

`PreviewStaged` returns a bounded staged-only patch and SHA-256 fingerprint bound to HEAD; it does not transmit data or authorize a write. Unborn HEAD and unresolved conflicts fail closed. `CreateWorktree` accepts an exact commit OID, new branch and absolute paths, and requires host admission around the effect. Checkout may run repository hooks or filters: the host must authorize trusted execution, resolve identities, serialize writers and reconcile uncertain failures. No consumer write route is enabled by this change. Never retry an uncertain mutation automatically. Removal, stage/unstage and commit execution are covered by the subsequent slices below.

## Third slice — index operations

`ApplyIndex` supports explicit literal-path stage/unstage and normal commit, bound to an observed branch ref, HEAD and staged fingerprint. Requires synchronous host admission, trusted hooks/filters, workspace exclusion and approved policy. Stage selects paths, not content snapshots; review staged output before separate commit approval. Detached/unborn HEAD, unresolved conflicts, sequencer states and stale plans fail closed. Commit preserves hooks/signing, verifies resulting tree, parent and branch, and reports ambiguous failures as uncertain. No automatic retry, push, force or history rewrite. Consumers must not expose mutation endpoints until their authorization/lease boundaries are implemented.

## Conservative worktree cleanup

`RemoveWorktree` requires host admission with no active users/agents, exact paths, observed HEAD and an authorized integration commit. It verifies linked non-primary registration, no lock/prunable/detached state, no operation in progress, no tracked/untracked/ignored changes and ancestry to the integration commit. No force/prune or branch deletion. Squash/rebase integrations without ancestry proof are refused; the host must provide a separately reviewed recovery workflow. The host remains responsible for filesystem identity and exclusion during the operation.

Local mutation callbacks are single-use and must run synchronously under host admission. Missing, duplicate and late callbacks are rejected; a swallowed effect error is not reported as success. This guard does not replace host leases, filesystem authorization or reconciliation.
