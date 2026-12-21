# Arquitetura e fronteiras

Status: pré-alpha. O SDK é biblioteca, não um segundo control plane. Nexus e Calango mantêm seus próprios bancos, runtime de domínio, autenticação de usuários, orçamento, aprovações, UX e releases.

## Base histórica S0

- `model`: contratos neutros de identidade de conta, provider, uso, capabilities e falhas.
- `classifier`: classificação e intervalo de retry extraídos do Nexus, sem executar ações.
- `quota`: projeção de snapshots já obtidos pelo host e gates de elegibilidade. Não consulta credenciais ou rede. Seleção de modelo, frescor, autorização, orçamento e efeitos externos precisam de validação pelo host. Estados UNKNOWN e UNSUPPORTED não são permissão automática. Preservamos comportamento upstream para caracterização; revisar casos de status ERROR, janelas expiradas, grupos/modelos e cooldown antes de integrar em decisões automáticas.

## Fases previstas na base S0

S1 provider specs e discovery (desacoplar runtime); S2 contas, probes, escopo e cache; S3 routing/failover, cancelamento, leases e idempotência; S4 comunicação tipada entre agentes; S5 capacity/cost/HUD e React; S6 coordenação opcional entre processos. Ver Nexus #235 e Calango #128.

As duas seções acima registram o recorte inicial, não o inventário atual completo. As implementações posteriores estão descritas nas seções seguintes; sua existência não dispensa os gates de consumidor, provider real ou paridade.

Troca de contas exige autorização explícita, termos do provider, isolamento, identidade verificada e ausência de side effects ambíguos. Não retomar sessão entre contas sem capacidade demonstrada. SDK não deve depender dos produtos. Delegação não concede privilégios, não inicia agentes diretamente e não replica MissionRunner. HUD consome read models, nunca faz probe. Bibliotecas isoladas não impõem limites globais entre processos.

## Antidivergência

Mover código, fixtures e testes como lote. Publicar versões imutáveis após aprovação jurídica e CI; consumidores pinam módulo e validam a mesma suite. Manter wrappers temporários com prazo de retirada e rollback. Não usar replace local em releases. Nenhuma remoção de código no consumidor sem paridade. Não usar dependência AGPL em biblioteca MIT sem autorização específica. Sem release automática enquanto gates legais, de qualidade e de integração estiverem abertos.

## Gates

`go test ./...`, `go test -race ./...` (ambiente com CGO), `go vet ./...`, `gofmt`; Linux/Windows/macOS. Testes de provider real somente autorizados. Gates de consumidores separados; não modificar releases em estabilização. Ver NOTICE e Nexus #74 para revisão jurídica. Versão Go 1.23 inicial por compatibilidade; upgrade depende de ADR.

## Segundo recorte

Provider specs e runtime discovery, parsing de quota Claude/Gemini, envelopes de coordenação, threshold de capacidade, motivo/gate de fallback e DTOs/seleção de foco HUD. Os contratos de CLI preservam o inventário histórico de flags; não são recomendações de segurança nem autorização para execução. O host deve implementar isolamento, secret store e integração com APIs suportadas. Não há execução de probes nem transferência de sessão neste lote. O gate de fallback exige conta distinta autorizada, termos permitidos, orçamento, evidência de quota fresca e fronteira segura. O host revalida e reserva antes de iniciar. Coordenação preserva formato Nexus para adapters; status e IDs são controlados pelo host, não pelo modelo. O SDK não materializa tarefas. HUD é projeção read-only; UI e tipos específicos de produto ainda exigem adapters.

## Revisão de segurança

SelectFallback exige QuotaScope derivado da observação original, e não copiado da identidade atual; deve coincidir com Scope integralmente. Model e GroupMapped são explícitos, QuotaGroup corresponde ao pool do modelo. Janelas desconhecidas/expiradas não autorizam seleção. O host é responsável por obter e vincular evidência autêntica, lease e execução. Classify recebe somente diagnósticos confiáveis, nunca texto gerado pelo modelo.

## Contratos de adapters e gate de execução

O pacote providers define portas neutras de descoberta, autenticação, quota, execução tipada e continuidade. No contrato inicial ainda não havia implementação de subprocesso; os runtimes concretos posteriores estão descritos abaixo. O parser Codex aceita o resultado de account/rateLimits/read após o host comprovar home isolado e identidade externa; transporte oficial, locks e lifecycle permanecem vinculados aos ports e à autorização do host. Não confundir fixtures ou disponibilidade de um runtime com homologação real de autenticação por provider.

## Recorte de implementação S2–S6

Codex: `providers/codex.RunExec` executa um plano de launch autorizado, stdin e stdout JSONL, sem retransmitir stderr ou executar retry. O decode emite mensagens de agente completas (não deltas de tokens), mede uso apenas quando turn.completed fornece ambos contadores e exige sucesso do processo. `StartStdioRPC` é transporte transiente; o host adquire lock de manutenção, cria processo com ambiente isolado e comprova identidade antes/depois. Protocolo quota-only em providers/parsers/codex. Ainda não há implementação real de auth/refresh e locks para todos os providers.

`UsageCache` deduplica em processo, TTL/backoff, escopo completo de owner/identidade e revalidação de autenticação; o host deve obter identidade e geração confiáveis. `routing.AdvanceHandoff` é transição pura, persistência e efeitos idempotentes via host. `lease.Coordinator` exige CAS durável e fencing no ponto de escrita, não toma recurso expirado sem prova de quiescência; MemoryStore não coordena processos. `coordination.Admit/Resolve` exige autorização, run/turn/lineage e transação host. `capacity.Observe` projeta observações; scheduler e entrega de alertas permanecem do host. `cost.Summarize` mantém estimado/medido/unknown separados e rejeita duplicidade/overflow. UI React consome projeções, sem probes/routing. Testes herméticos não são certificação de provider real.

### Store de lease em arquivo (opt-in local)

`lease.NewFileStore(dir)` oferece CAS e fencing duráveis para processos participantes no mesmo host e sob o mesmo usuário do sistema operacional. O host escolhe e configura o diretório compartilhado entre seus produtos; não há caminho global padrão nem ativação automática. O diretório usa permissão POSIX `0700`, os arquivos `0600`, identidades canônicas são HMACadas antes da persistência, gravações substituem o snapshot por rename atômico e um lock advisory de sistema operacional serializa leitores/escritores entre processos. No Windows, o host deve fornecer diretório com ACL do usuário. O store se destina a filesystem local; não promete coordenação em rede, entre hosts ou entre usuários.

A expiração não permite takeover: o host precisa reconciliar a geração anterior e provar quiescência antes de passar o fence anterior a `Coordinator.Acquire`. Todos os participantes precisam respeitar o mesmo store e o host ainda deve validar o fence atomicamente no boundary do efeito. O store não consegue impedir um provider já lançado, não prova encerramento de processos antigos e não coordena uma versão de produto que não o consome. Portanto, não estabelece sozinho paridade simultânea entre Nexus e Calango nem consistência de orçamento. Testes locais/cross-process não substituem homologação dos consumidores e das plataformas.

Referência pública para Codex exec JSONL: https://developers.openai.com/blog/eval-skills. Nenhuma mudança no Nexus neste recorte.

O fallback pago agora exige reserva do ledger vinculada ao owner, run, escopo, modelo, valor e expiração; o host deve consumir a reserva atomicamente antes do dispatch. O QuotaView transporta identidade e expiração originais do snapshot. Sem esses campos o fallback automático é inelegível.

## Runtime estruturado compartilhado

`providers/process.Run` centraliza stdin, cancelamento, execução e sanitização de falhas. Codex e Gemini usam o mesmo runner, com decoders independentes. Gemini usa `--output-format stream-json` (https://geminicli.com/docs/cli/headless/), emite apenas mensagens de assistente e exige result.status=success, sessão e saída, além do exit code zero. Contadores ausentes/inválidos continuam desconhecidos. Fixture de subprocesso não certifica versão ou autenticação real. O host precisa validar launch e política; não habilitar provider automaticamente.

Claude Code: `providers/claude.RunFreshExec` aceita somente launch autorizado de sessão nova e single-shot. Parser filtra mensagens de raiz, deduplica UUID e ignora subagentes/deltas duplicados. Exige resultado bem-sucedido, sem turno pendente/deferred tool, sessão consistente e exit zero. Contabilização de volume usa modelUsage incluindo cache e subagentes; usage top-level não prova volume total e total_cost_usd é estimativa local, não cobrança. Falhas e totals de sessões retomadas não autorizam contabilização como turno novo. Referências: https://code.claude.com/docs/en/headless e https://code.claude.com/docs/en/agent-sdk/cost-tracking. Framing JSONL comum aos três adapters limita bytes/eventos e mantém falhas sticky. Não habilitar Claude no Calango sem autorização, isolamento de ferramentas, auth e homologação real.

## Shared admission and quota boundaries

Quota batch coalescing uses the complete owner and credential scope; raw diagnostics are not exported. Ranking is advisory, and an unresolved target group is not a fallback to another model. The Codex registry group matches the existing parser contract; strict automatic routing requires an exact observed model, not a family alias. The shared lease lifecycle keeps the fence through host ledger completion and never infers quiescence from time or a failed process. Host-owned storage, authorization, and process-tree reconciliation remain required. The runtime identifies proven pre-dispatch failures separately from errors after process launch. No product can bypass the same safety gate by using ranking directly.

The dedicated Codex quota adapter now centralizes identity generation, local auth checks and the official RPC protocol behind host-provided credential readers, maintenance locks and command factories. The SDK does not own consumer credentials. The tariff reader and arithmetic live under cost; hosts retain the price table path and financial authorization. The consumer-pin CI job emits the verified immutable Go module version and checksums for the exact same-repository PR head as well as pushes.

## Shared execution, conformance and usage contracts

`providers/process.Run` keeps its signature and behavior; `RunWithOptions` adds `Options.ProcessGroup`. With that option the CLI starts in its own process group on POSIX (setpgid) or suspended in a Windows job object, and cancellation kills the whole tree instead of only the direct child. On Windows the assignment and the resume run right after `Start`, in the same goroutine: `os/exec` publishes `cmd.Process` inside `Start`, so a watcher goroutine would read that field concurrently with the write, which the race detector reports. A failed assignment is fail-closed: the suspended CLI is killed before the error is returned, so no unattached process is left behind and, because the CLI never ran, the host may retry. The host still owns launch policy, environment, sandbox and the decision to cancel; platforms without a POSIX group or a Windows job object keep the previous behavior. `Run` remains the default and the option is additive.

`providers/conformance` publishes the shared finish vocabulary (`succeeded`, `failed_before_output`, `failed_after_output`, `canceled`, `auth_failed`, `unavailable`) and `Evidence`, with `Boundary`/`FallbackAllowed` delegating to `routing.CanAdvanceChain`. `Check` is the assertion helper hosts reuse in adapter tests; it validates the vocabulary and compares outcome and fallback. The package performs no parsing and selects no account.

`providers.UsageCounter` accumulates cumulative streaming counters monotonically: a duplicated, late or out-of-order event never lowers the total, a missing side stays unknown instead of becoming zero, and `Fill` only writes the sides that were observed. Hosts keep their own estimate and ledger policy.

### Shared lifecycle for non-turn subprocesses

`process.Start(cmd, Options)` returns a value `Command` with private fields; `Command.Wait` reaps and releases group resources after the cancellation callback has finished. Configure I/O before Start; retain one owner, call Wait exactly once, and do not copy a command after beginning that use. No mutex/Once is copied. `RunWithOptions` delegates this lifecycle while retaining its decoder, bounded diagnostics and classification.

`CheckLoginStatusWithOptions` and `StartStdioRPCWithOptions` reuse that lifecycle without pretending a login status or quota RPC is a model turn. Their original APIs retain zero-option behavior for external consumers. `DedicatedQuotaConfig.ProcessOptions` applies to both its login command and app-server. The host still chooses the verified executable, HOME, environment, working directory, arguments, authorization and when to cancel; RPC keeps its framing/pipes/serialization and owns Wait through idempotent Close.

Explicit `ProcessGroup:true` fails closed if Windows job allocation/assignment fails or if the platform supports neither POSIX groups nor Windows jobs. Setup and arm run in the goroutine performing Start; failure before execution kills/reaps/releases before returning. An already externally started command or an error after execution cannot acquire a no-dispatch certificate. Groups/jobs manage cancellation and lifecycle, not tool authorization, sandboxing or containment of a deliberately evasive process.

Requested Windows jobs also enable `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` before Start. The handle is not inheritable: normal Wait closes it and terminates any remaining job members, while abrupt owner termination closes the last owner handle without depending on Go cancellation or defers. Failure to configure that limit is a pre-dispatch error. This is Windows job ownership behavior, not sandboxing or a POSIX guarantee after abrupt owner death; zero-option callers are unchanged.

Portable regressions launch the test executable and observe an owned descendant on loopback before cancelling; cover status, concurrent Close and cancellation of a pending RPC. Windows failure cases require an actual suspended process to remain unexecuted and be reaped. Fixture authentication/quota are not real provider evidence.

## Provider Manager lifecycle and adapter boundary (#13–#16)

The stacked lifecycle slice adds ProfileService with owner-scoped Create/Get/List, revision-checked rename and enable/disable, explicit login/logout and independent refresh. Host ProfileStore implements durable CAS/uniqueness; WithExclusive must coordinate auth, profile edits and dispatch across physical aliases, retain ambiguous fences and hold the boundary until completion. The service writes UNVERIFIED before external auth effects or refresh. Successful CLI login alone is never authentication evidence. Stored status is advisory: host must verify identity, enabled state and authorization again for dispatch. No credential is stored, imported or deleted by the SDK.

Registry.Catalog returns only explicitly registered, policy-allowed adapters; declared login, quota and resume capabilities are intersected with implemented ports. RunVerified uses explicit authorization and host admission, checks full account identity, and requires a persisted matching session binding plus provider verification for resume. It has no automatic retries, model switching or cross-account continuation. The new controlled React ProviderManager emits host-authorized action intents only (no network/credentials); hosts render dialogs, enforce permissions and handle CAS revision strings, errors, confirmation and persistence. It is not integrated into either product yet. The existing #12 and its consumer PRs remain unchanged; integration follows independent review and exact-pin CI. Additional adapters, installation/update execution, real login/revocation, process-tree containment and cross-process authority remain open.

## Cache de versão de CLI

`runtime/versionprobe.Cache` coalesce consultas autorizadas de versão, vinculadas ao caminho/metadados do binário, argumentos, ambiente e diretório. Não é fonte de autenticação ou admissão. O host deve invalidar o cache ao atualizar a instalação; os metadados do arquivo não são uma promessa de detecção de toda substituição possível.

O limite de 256 runners ativos inclui gerações invalidadas. `Invalidate` limpa resultados e o índice de coalescing, mas não libera capacidade de processos ainda em execução. Cada runner libera seu slot somente ao retornar. Cancelar um waiter não cancela a consulta compartilhada nem libera seu slot; callers posteriores à invalidação não aderem ao flight antigo. A publicação de resultados antigos continua impedida pela geração e identidade do flight.

O runner recebe contexto com prazo de 5 segundos e deve respeitar cancelamento. O cache não abandona trabalho externo para declarar capacidade livre. Resultados utilizáveis têm TTL de 60 segundos e falhas sanitizadas de 10 segundos; a expiração ocorre na igualdade do prazo. Os testes de invalidação exercitam saturação, cancelamento de waiters, recuperação de capacidade e conclusão de geração antiga após a nova.
