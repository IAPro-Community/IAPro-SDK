# External usage report ingestion

Reference: https://ccusage.com/guide/json-output (focused daily rows use date; unified rows use period/agent). Original implementation, no external source code imported.

ParseCCUsageDaily accepts bounded JSON bytes supplied by the host and projects only daily token aggregates. Explicitly select claude, codex, gemini, opencode or all. Keep missing fields absent; do not sum token buckets across different provider semantics. No implicit process launch, file reads, network access, cost conversion, identity inference or quota estimation.

Host integration: use a user-approved, pinned local collector with telemetry disabled and documented command flags. Treat reports as mutable daily snapshots, keyed by source/device/date with replacement semantics, not append-only invocations. Never add unified all totals to focused totals or to the existing Claude scanner or managed ledger. Aggregate local evidence remains unattributed unless independently reconciled. Actual subscription spend and API-equivalent estimates require separate evidence. Account-level telemetry remains the capacity package's responsibility. Validate report formats with pinned real tool fixtures before enabling in Nexus.
