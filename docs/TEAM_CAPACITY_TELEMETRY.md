# Team capacity telemetry (v1 candidate)

The SDK remains a library. ProjectTeamCapacity is a privacy-minimized projection of an already acquired UsageSnapshot; it is not an agent, organization database, policy enforcement or an upload client.

Host obligations: explicit enrollment and consent, server-issued opaque assignment UUID, current verified identity binding and canonical quota group/window keys. Never serialize TeamBinding, raw UsageSnapshot, diagnostics, prompts, profile aliases, tokens or filesystem paths. A personal subscription is opt-in; provider-wide quota may include private use and cannot attribute that use to work. Do not use this payload as execution authorization. Unknown, expired or missing data must not imply availability; a reset is not proof of replenishment.

The receiver must authenticate devices, derive tenant/member/assignment authorization from its own registry, reject revoked assignments and replay/out-of-order samples, validate bounds and timestamps, expire data independently of the collector, and implement retention/deletion. No network calls or permissions are added by this slice.

External references for later review (no code copied): Token Monitor and Usage Monitor for local collection/synchronization, Claude Tuner for team UX, CodexBar for adapter discovery, token-burn for rate forecasting/OTel. Audit licenses, data flows and supported provider interfaces before importing any code; prefer official read-only APIs and reuse existing SDK adapters.
