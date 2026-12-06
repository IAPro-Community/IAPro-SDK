# Git & worktree infrastructure

Status: shared operational primitives and advisory Git intelligence; not a complete Git manager.

The SDK owns reusable Git observations and future deterministic plans. Nexus and Calango retain workspace authorization, agent lifecycle, runtime coordination, user approvals, persistence, credentials and UI. No editor is in scope. No second orchestrator or required daemon.

## Current API

`gitops.Client` uses a host-supplied context-aware Git command factory. Only authorized absolute working directories may be passed. Status uses porcelain v1 NUL framing (including rename sources), worktree listing uses porcelain NUL framing, and errors must never be presented as clean. Output and execution time are bounded. No remote network requests, commits or branch mutations are implemented in this slice. `SuggestStagedCommit` offers a conservative metadata-only Conventional Commits subject for staged files, without model calls. It does not claim semantic understanding or execute the suggestion.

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

`PreviewStaged` returns a bounded staged-only patch and SHA-256 fingerprint bound to HEAD; it does not transmit data or authorize a write. Unborn HEAD and unresolved conflicts fail closed. `CreateWorktree` accepts an exact commit OID, new branch and absolute paths, and requires host admission around the effect. Checkout may run repository hooks or filters: the host must authorize trusted execution, resolve identities, serialize writers and reconcile uncertain failures. No consumer write route is enabled by this change. Never retry an uncertain mutation automatically. Removal, stage/unstage and commit execution are covered by subsequent slices.

## Third slice — index operations

`ApplyIndex` supports explicit literal-path stage/unstage and normal commit, bound to an observed branch ref, HEAD and staged fingerprint. Requires synchronous host admission, trusted hooks/filters, workspace exclusion and approved policy. Stage selects paths, not content snapshots; review staged output before separate commit approval. Detached/unborn HEAD, unresolved conflicts, sequencer states and stale plans fail closed. Commit preserves hooks/signing, verifies resulting tree, parent and branch, and reports ambiguous failures as uncertain. No automatic retry, push, force or history rewrite. Consumers must not expose mutation endpoints until their authorization/lease boundaries are implemented.

## Conservative worktree cleanup

`RemoveWorktree` requires host admission with no active users/agents, exact paths, observed HEAD and an authorized integration commit. It verifies linked non-primary registration, no lock/prunable/detached state, no operation in progress, no tracked/untracked/ignored changes and ancestry to the integration commit. No force/prune or branch deletion. Squash/rebase integrations without ancestry proof are refused; the host must provide a separately reviewed recovery workflow. The host remains responsible for filesystem identity and exclusion during the operation.

## Shared review and advisory intelligence

`Repository`, `Diff`, `Refs`, `History` and `Compare` provide canonical checkout observations, scoped tracked-file patches, cached refs, bounded commit history and exact-OID divergence. `AdviseSync` requires host-proven fresh upstream and clean state; it does not fetch or mutate. `SuggestBranch` provides an ASCII candidate, not permission to create a branch. `ParseCommitProposal` accepts strict JSON containing an observed staged fingerprint and complete, disjoint whole-file groups with Conventional Commits subjects. The host must obtain status and preview under its own lease, authorize disclosure, use the existing verified provider runtime and apply budget/tool restrictions before any inference. The parser never invokes an AI or executes a proposal; semantic correctness, secret screening, project-specific conventions, rename source handling and separate staged review/approval are still host responsibilities. Hunk grouping and recovery remain pending; sync, merge preview and recipe contracts are covered by subsequent slices. No new dependencies.

`ReviewCommit` obtains staged-only status between two matching fingerprints. `CommitPrompt` builds a bounded JSON prompt for the existing host-approved model gateway, refusing truncated or unstaged input; no automatic dispatch. `AssessReview` projects unknown status, active writers, protected targets, conflicts and sensitive-path hints. This is not a complete secret scanner or an admission mechanism. The consumer must implement actual policy and use a tool-restricted provider before sending source. All model output remains a proposal.

## Merge preview, recipe contracts and repository admission

`PreviewMerge` uses Git 2.38+ merge-tree with exact local OIDs and distinguishes documented conflict exit 1 from failures. It does not update refs, index or checkout, but may create tree objects and run trusted merge drivers. It is not semantic validation. `RepositoryLeaseKey` maps a host-proven physical repository identity into the existing SDK lease coordinator; consumers must agree on owner/identity/store and fence lifecycle. `Recipe` provides advisory ordered steps for start, safe commit, delivery and cleanup, not a runtime. `PreviewStaged` now includes the full staged index record list in the fingerprint and compares it before/after patch capture; old fingerprints become stale by design. Creation admission now rejects no-op approval callbacks and repeat effects. No external dependencies or automatic dispatch.

## Explicit synchronization

`ApplySync` implements fetch of one configured remote branch to its tracking ref, normal non-force push of an exact approved HEAD to one branch, and local fast-forward-only integration of an exact commit. It never auto-pulls, prunes, rebases, pushes all branches, or retries. Push/fast-forward require a clean checkout. Host admission must authorize effective remote URLs/rewrites, credential helpers, Git configuration, hooks, approval and exclusion; the SDK does not know remote identity or prohibit external writers by itself. Normal push protects against non-fast-forward but does not provide a remote compare-and-swap on the advertised head. Real local bare-repo tests exercise fetch, push and fast-forward without network credentials. Remote GitHub/GitLab PR/MR APIs and consumer UI remain separate follow-up work.

## Provider-backed commit suggestions

`SuggestWithProvider` uses `providers.Registry.RunVerifiedReadOnly`, sharing host account verification, authorization and runtime admission instead of introducing a second provider client. It requires a fresh request, explicit disclosure approval for the fingerprint and exact prompt, and a provider adapter that declares no side effects. Host must enforce no-tool capability, budget, source disclosure and accounting. Output is bounded, validated and never executed; usage evidence remains available even for invalid proposals. Fixture tests exercise authorization denial, effectful adapter refusal and successful/invalid structured responses. No live provider or credentials used. Existing CLI adapters with side effects are deliberately ineligible; consumers must configure a truly tool-free model path. Semantic review is not automatic commit execution.

## Branch lifecycle

`ApplyBranch` implements explicit local branch creation (no checkout), clean-only switch to an existing unoccupied branch, and attachment of an existing branch to a new linked worktree. Plans bind current branch/HEAD and target OID and verify after execution. No remote guessing, force, deletion or ref rewrite. Host admission still owns workspace exclusion, destination authorization, hooks and configuration. The Nexus existing-branch attachment path can now migrate to this contract when consumer tests establish parity.

## Reconciliation of parallel SDK work

Integrated PRs #22 (shared synchronous, single-use admission guard) and #23 (paginated exact-OID history, local branches and file-level comparison), preserving their original commits. All local Git mutation paths, provider verified execution (including read-only semantic suggestions) and profile mutations use the same admission guard. Late/missing/duplicate invocations are rejected and effect errors cannot be swallowed by a host. The guard does not establish host exclusion. History has a single canonical paginated API; see [Git read models](GIT_OBSERVATIONS.md). Commit endpoints validate exact object identity and repository hash format; no moving ref or hex-shaped alias is accepted. Final integrated CI and consumer validation remain separate.

## Partial staging

`ReviewHunks` and `ApplyHunks` support selected textual hunks of an existing regular tracked file, using exact observed branch, HEAD, staged index and full scoped patch. The caller supplies only issued hunk IDs; the SDK regenerates the patch under the shared synchronous admission guard, checks it with Git, and applies or reverses it in the index only. Binary files, renames, adds/deletes, mode changes and submodules require whole-file operations. External writers are excluded only by cooperating host policy; stale previews are rejected. No arbitrary client patch or working-tree overwrite is accepted. Hunk-based AI grouping across multiple files remains separate.

## Recovery and operation journal

`CreateCheckpoint` records an exact committed HEAD in a new `refs/iapro/recovery/<id>` reference via compare-and-swap against the absent ref. It never overwrites a checkpoint or saves uncommitted data. `Checkpoint` resolves the preserved commit, which can be recovered using an admitted new branch/worktree without resetting the current checkout. Retention/deletion must be explicit host policy. `RunJournaled` reserves an operation ID through a durable host `JournalStore` before an already-admitted effect and records success or uncertainty afterward, including canceled requests. Duplicate IDs and pending/uncertain results require reconciliation, never automatic replay. The SDK supplies the protocol and concurrency fixture tests, not a host database implementation. Recovery is limited to committed checkpoints; no general undo or dirty-worktree restoration is implied.

## Explicit history operations

`ApplyHistory` supports a single non-root, non-merge commit cherry-pick or revert on a clean checkout with an immutable recovery checkpoint of the approved HEAD. Revert requires target ancestry. Both operations preserve normal Git hooks and require host exclusion/admission. Conflicts remain for explicit reconciliation; no automatic abort, reset, force or retry. History rewrites (rebase, squash, amend, fixup) and stash lifecycle are still separate work.

## Project policy and local secret hints

`EvaluatePolicy` evaluates host-owned protected refs, allowed branch prefixes, conventional subjects, issue linkage and a fingerprint-bound independent secret review. It remains preflight; project policy must be revalidated inside host admission. `ScanAddedSecrets` runs bounded local heuristics for added lines (private-key markers, common GitHub/AWS identifiers and credential assignments) and returns rule/line only, never matching values. Binary/oversized/invalid inputs are incomplete. This does not replace a vetted secret scanner or authorize model disclosure.
