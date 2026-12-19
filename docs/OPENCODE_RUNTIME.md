# OpenCode structured runtime — experimental (#15)

Protocol reference: https://github.com/anomalyco/opencode/blob/v1.18.30/packages/opencode/src/cli/cmd/run.ts ; independently written parser, synthetic fixtures, no upstream source copied. The root JSONL stream provides text, step and tool events, but not all descendant activity. Upstream reports missing final events: https://github.com/anomalyco/opencode/issues/26855 and https://github.com/anomalyco/opencode/issues/49300.

The SDK provides a bounded decoder and a host-launched fresh execution helper. It rejects malformed, conflicting, cross-session, incomplete and error streams; forwards only text; and requires both a stop event and host terminal verification. A zero exit code alone is insufficient. Root-only token counters cannot establish whole-tree usage, so usage remains unknown. Tool output, reasoning and raw diagnostics are not forwarded.

Host requirements: verified CLI version, dedicated server and profile/config/workspace, no attach/resume/share, explicit tool permission policy and model budget, trusted terminal verifier tied to the same fresh session and quiescence, cancellation/reconciliation of uncertain effects. Do not assume HOME alone isolates background servers. Process-group cancellation reuses the shared runner; it does not establish server isolation.

No provider registration, live probe, account capability, automatic retry, quota/cost reporting or session resume is enabled. Real authorized OpenCode conformance and integration in Nexus/Calango remain gates. Synthetic tests are not real-provider evidence.
