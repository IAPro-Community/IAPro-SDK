# Changelog

## Unreleased — notifications at the fixed Connect address

- The phone launcher can subscribe to notifications of each paired machine. The subscription goes to the machine through the admitted channel (`push.state`, `push.subscribe`, `push.unsubscribe`), so it survives a new tunnel address and the registry learns nothing about it.
- `session.open` may carry a product route, sent when a notification is tapped. The machine decides which routes it accepts; the address must still be its own signed endpoint.
- The Worker serves `/notifications.js` and allows `worker-src 'self'`. That worker has no fetch handler and stores nothing.

## Unreleased — Windows job ownership cleanup

- Configure requested Windows jobs with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` before any subprocess starts. Failure to configure ownership closes the handle and refuses dispatch.
- Terminate remaining Windows descendants when `Command.Wait` closes its job after normal CLI exit, and when the owning process is terminated before its Go cancellation/defer cleanup can run. Zero-option commands retain their existing behavior; no corresponding abrupt-owner-death guarantee is added on POSIX.
- Add real Windows process regressions for successful Wait with a live descendant and forced owner death with a live CLI/grandchild. An outer cleanup job remains open throughout assertions, so cleanup cannot manufacture the observed result.

## Unreleased — shared non-turn subprocess lifecycle

- Add `process.Start`/`Command.Wait` so ordinary authorized commands and stdio transports share the turn runner's setup/start/arm/wait/release mechanics without inventing model events or decoders.
- Add Codex `CheckLoginStatusWithOptions`, `StartStdioRPCWithOptions` and `DedicatedQuotaConfig.ProcessOptions`; existing entry points retain zero-option behavior. Login status and the quota app-server can both request descendant cleanup.
- Fail before execution when a requested Windows job cannot be created/assigned or the platform cannot supply process-group cleanup. Preserve the distinction between no dispatch and an actual failed process.
- Add real subprocess regressions for cancelled login, concurrent RPC Close, pending RPC cancellation, default status classification and dispatch failures. Portable liveness checks distinguish native Winsock refusal from Go's synthetic POSIX errno on Windows; host credential, environment, permission and quota policy remain unchanged.

## Unreleased — bounded version discovery across invalidation

- Keep the active CLI version-probe limit across cache invalidation and cancelled waiters. Invalidated runners retain their slot until they actually return; the new generation cannot start additional subprocesses beyond the bound.
- Add concurrent invalidation regressions for active/cancelled waiters, capacity recovery and stale-generation completion without changing the public cache API.

## Unreleased — shared capacity pacing, measured-percent predicate and multi-home PATH

- Add `capacity.DetermineCollectionInterval`: degraded states poll faster, failures back off, low-power hosts poll rarely and a probe floor is always honored. The host keeps the polling loop.
- Add `quota.HasMeasuredPercent` so hosts share the rule that decides whether a usage status carries an exact percentage (`LIVE`, `CACHED`, `ESTIMATED`, `RATE_LIMITED`).
- Add `runtime.EnhancedPATHForHomes`: `EnhancedPATH` with explicit home directories in priority order, so a host can keep its real toolchain ahead of an isolated profile home.

## Unreleased — Nexus parity for runtime, classifier and flag normalization

- `runtime.ResolveCommand` resolves npm-generated `.cmd` shims to their real `node.exe`/script target instead of routing the prompt through `cmd.exe`, and prefers `PATHEXT` candidates over an extensionless shim. Existing hosts keep the same launcher kinds.
- `classifier.Classify` recognizes `RESOURCE_EXHAUSTED`, reached-usage-limit and provider upgrade/quota diagnostics, and parses quota-window resets (`resets in 167h58m45s`, `resets at 15:30`, `resets at 3pm`). A quota failure now carries `RetryAfter`/`ResetAt` when the provider declares a reset; retry hints remain overflow-safe.
- Add `providers/spec.NormalizePreservingRepeatedArgs` for providers that accept repeatable native flags such as `--add-dir`; `Normalize` keeps deduplicating. Alias expansions no longer repeat the same flag.

## Unreleased — reset-aware scheduling

- Add `quota.ModelGroup.ReplenishUrgencyAt`, `QuotaView.ReplenishUrgencyForTierAt/ForKeyAt` and `QuotaView.SchedulingPointsAt`: quota that resets soon is ranked first, an almost empty account never wins on urgency alone, and a group without a future reset time has urgency 0 (nothing is invented).
- `routing.RankAndSelect` scores `remaining × (1 + urgency)` and reports `CandidateOutcome.ReplenishUrgency`; without reset times the ranking is unchanged.

## Unreleased — durable optional lease store

- Add `lease.FileStore` with OS-level process locking, atomic snapshot replacement, durable monotonic fencing generations, and salted account-key digests.
- Keep the location and opt-in under host control. Guarantees are limited to participating processes of the same OS user on the same local host; lease expiry still requires host reconciliation and does not terminate a provider process.

## Unreleased — cost evidence projection

- Add a provider-neutral cost read-model projection with distinct reported, API-equivalent estimate, inferred, and unclassified amounts, plus nullable token and performance evidence.
- Keep ledgers, attribution dimensions, billing interpretation, budgets, anomaly policy, and atomic reservations host-owned.

## Unreleased

- Catálogo de modelos Codex tipado (`codex debug models`, `--bundled` por padrão) em `providers/parsers/codex` e `providers/codex`, com rejeição de payload vazio, slug duplicado ou entrada sem slug.
- Grupo de quota Codex vem de `spec.MustGet("codex").DefaultModelGroup()` em vez de literal fixo; `Spec.DefaultModelGroup` expõe o grupo primário declarado.
- `providers/process.RunWithOptions` adiciona `Options.ProcessGroup` sem alterar `Run`: POSIX usa grupo de processos próprio e Windows usa job object armado logo após `Start`, na mesma goroutine que iniciou o comando, com o CLI suspenso até a atribuição; falha de armamento encerra o processo e devolve erro. O cancelamento encerra os descendentes do CLI. `Run` mantém o comportamento anterior.
- `providers/conformance` centraliza o vocabulário de desfecho e `Evidence`, delegando o avanço de cadeia a `routing.CanAdvanceChain`, com helper de asserção para os testes de adaptador dos hosts.
- `providers.UsageCounter` acumula contadores cumulativos de streaming de forma monotônica: evento duplicado ou fora de ordem não reduz tokens, e um lado ausente continua desconhecido.

## Unreleased

- Inicialização do módulo Go e extração de tipos, classificação de falhas e projeção/gates de quota do Nexus.
- Testes de caracterização portados e regressões de quota desconhecida/grupos independentes.
- Sem tag, sem publicação de pacote e sem integração em consumidores.

- Extração de provider specs e goldens, descoberta de executáveis, parsing de quotas Claude/Gemini, coordenação tipada, transições de capacidade e modelos HUD.
- Gate de fallback conservador com testes; não executa handoff nem transfere sessões.

- Corrigir fixture OpenCode: revisão nativa continua não verificada, sem flag obsoleta.
- Classificação HTTP tipada e gate de fallback de cadeia explícita para consumidores.
- CI publica metadados Go da revisão imutável para integração dos consumidores.

- Endurecer fallback: identidade da evidência de quota, grupo/modelo explícitos, janelas válidas e proteção contra overflow no retry.

- Rejeitar percentuais ausentes ou inválidos, proteger specs de mutação, exigir ausência de efeitos após reconciliação e clonar timestamps de coordenação.
- Adicionar contrato neutro de adapters e normalização do resultado de quota Codex com identidade e bloqueio oficial.

- Adicionar cache de quota isolado, runtime Codex JSONL e RPC, transições de handoff, lifecycle de coordenação, fencing por CAS, projeção de capacidade e evidências de custo.
- Adicionar componentes React read-only e testes de renderização, com lockfile e typecheck.

- Consolidar execução estruturada em providers/process e adicionar decoder/runtime Gemini stream-json com fixtures, terminal obrigatório e contadores opcionais.

- Compartilhar framing JSONL bounded/sticky e adicionar runtime Claude Code para sessão nova single-shot, uso agregado por modelo e fixtures.
