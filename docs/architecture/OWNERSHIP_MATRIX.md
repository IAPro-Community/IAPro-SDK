# Ownership matrix — gate #36
Status: proposed, review required. One canonical implementation per shared responsibility, not one implementation per similar name.
| Domain | SDK owns | Host owns |
|---|---|---|
| Providers/accounts/quota | contracts, supported adapters, normalization, eligibility | secrets, authorization, persistence, configured identities |
| Routing/runtime | safe decision, process primitives, handoff invariants | execution authority, durable transaction, workspace and policy |
| Coordination | envelope, validation, limits, lineage | mission/task materialization and approvals |
| Capacity/cost/HUD | neutral projections and reusable UI | ledger, reservations, domain extensions |
| Git/worktrees/MCP | generic primitives after provenance and parity | repository policy, tool authorization, product UX |
| Remote Connect | identity, discovery, transport, admission, revocation, protocol, reusable UI | product operations, host authorization, storage configuration, branding |
No SDK imports from products. Similar DTOs are not automatically duplicates; prove semantic equivalence. No shared database or implicit credential sharing. See ARCHITECTURE.md and Nexus #235.
