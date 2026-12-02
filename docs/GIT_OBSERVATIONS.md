# Git read models — history, refs and commit comparison

Incremental SDK #20; related Calango #83/#86. No new dependencies or provider calls.

- `Client.History(ctx, dir, anchor, offset, limit)`: topological history anchored to a full commit OID; commit IDs, parents, commit timestamps and subject. Limit 1–100; offset 0–10,000. Reuse anchor and NextOffset; HasMore with absent NextOffset means the SDK's pagination ceiling was reached. Shallow history changes may invalidate pages.
- `Client.LocalBranches(ctx, dir, limit)`: bounded local heads sorted by full ref name; limit 1–500, Truncated signals more refs. Does not fetch remotes or expose remote configuration.
- `Client.CompareCommits(ctx, dir, base, target)`: file-level change status and rename source/similarity between two exact commits, not a merge-base diff. No contents or working tree changes. Rename detection is heuristic; output and process time use existing SDK bounds.

Only the host may authorize directory and object visibility; commit messages and paths are untrusted data and can be sensitive. These are observations, not permission to mutate or send data to a model. The host must sanitize Git environment/configuration and disable network access where required (including partial-clone lazy fetch). JSON transports may replace invalid UTF-8 filenames: use native path handling for mutations and do not infer write authorization from these DTOs.

Tests exercise real Git repositories and malformed framing. Consumer integration and native CI review remain separate gates.

The repository storage hash format (SHA-1 or SHA-256) determines the required OID length. Hex-shaped branch names and abbreviated objects are not accepted as anchors or comparison endpoints; the resolved commit must equal the supplied full OID.
