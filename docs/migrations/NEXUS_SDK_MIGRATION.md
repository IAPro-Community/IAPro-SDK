# Nexus migration — blocked pending #36
1. Inventory exact Nexus release and SDK candidate SHAs.
2. Characterize behavior, authorization and failure semantics with original tests.
3. Complete canonical SDK implementation and tests, independent review, immutable version.
4. In a later authorized Nexus PR, replace calls and delete superseded implementations, imports, assets and dependencies together. Keep only justified adapters.
5. Verify native and frontend regressions, remote E2E, static analysis and residual duplicate scan.
6. Rollback by reverting atomic consumer PR and pin, preserving compatible data; do not silently downgrade identity/protocol state. Document any irreversible migration before approval.
No consumer edits in current SDK-only phase. No production activation. Existing #24 and Nexus #235 remain open until their own acceptance criteria are met.
