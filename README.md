# IAPro SDK

Bibliotecas de infraestrutura de IA compartilhadas por Nexus, Calango e futuros produtos IAPro. Produtos, dados, políticas de negócio, bancos, cofres e releases continuam independentes.

**Status:** candidato `v0.1.0-rc.1` (MIT; padrão do ecossistema Apache-2.0 / MIT). Sem dependências de produtos, sem serviço central obrigatório e sem configuração de produção embutida.

## Pacotes

| Pacote | Escopo |
|---|---|
| `model` / `classifier` / `cooldown` / `quota` | Tipos neutros, classificação de falhas (int64 seguro), precedência de cooldown (`ResetAt > RetryAfter > Heuristic`) e elegibilidade/projeção de quotas |
| `providers/spec` | Contratos de sete CLIs e goldens (incluindo `CODEX_SQLITE_HOME` e OpenCode `UNSUPPORTED`) |
| `providers/parsers` | Normalização estruturada Claude, Codex e OpenCode (com classificação de erros JSONL no Claude e `"unknown"` quando duração Codex está ausente) |
| `providers` | Contratos de adapters, catálogo de modelos, cache de quota, execução Codex/Claude, OpenCode experimental opt-in, contador monotônico e transporte RPC Codex |
| `providers/conformance` | Vocabulário de desfecho e asserções reutilizáveis pelos adapters dos hosts |
| `providers/process` | Lifecycle seguro de subprocessos não-turn (`ProcessGroup` POSIX + Windows `CREATE_SUSPENDED` Job Object) |
| `ospty` | Primitiva fina OS PTY/ConPTY (kill de árvore Unix + Windows `CREATE_SUSPENDED` Job Object dinâmico 32/64-bit) |
| `runtime` / `runtime/versionprobe` | Descoberta de binários, shims Windows (`COMSPEC` local obrigatório, sem UNC), ambiente isolado e cache coalescido fail-closed |
| `routing` | Gate de fallback com trava de modelo explícito (`RequestedModel`), ranking determinístico e FSM de handoff |
| `coordination` | Envelope, admissão idempotente, limites, lineage e validação concreta |
| `capacity` | Thresholds, transições, fingerprints e telemetria de capacidade |
| `hud` / `schemas` | DTOs read-only e seleção de foco alinhados ao schema JSON `schemas/hud-cost-v1.json` |
| `cost` / `externalusage` | Projeção de evidência de custo, tabelas de tarifa (`math/big`) e decoders puros de relatórios (`ccusage`) |
| `gitops` | Única fronteira `git` hardened (`TrustRepoConfig: false` default), helpers `RevParse`/`MergeBase`/`DiffNames`/`ShowFile`/`Worktree*` |
| `lease` | Coordenação por CAS/fencing monotônico; stores em memória e em arquivo local (`FileStore` opt-in cross-product) |
| `skillscan` | Parser YAML frontmatter e walker seguro com symlink guard e limites |
| `remoteconnect` / `remoteconnect/wsadapter` | Descoberta autenticada, TLS 1.3 mútuo Ed25519, `ValidateEndpointURL`, `NewSessionOpenOperation`, fila de aprovação e adapter `coder/websocket` |
| `architecture` | Gates automatizados impedindo imports de produtos ou IDs de deploy de produção |
| `ui/react` (`@iapro/sdk-react`) | Componentes controlados, state machine Remote Connect, QR SVG, `RemoteMobileLauncher` com `scopeLabels` configuráveis e `CostPanel` com `currency` |
| `services/remote-registry` | Template genérico de Worker + D1 + cliente browser (sem `wrangler.toml` ou IDs de produção) |

## Status dos Consumidores

- **Calango** (`IAPro-Community/calango`, AGPL-3.0): consome o SDK por versão pinada imutável (Go).
- **Nexus** (`IAPro-Community/nexus`, Apache-2.0): consome o SDK em 24+ pacotes Go (incluindo `remoteconnect`, `externalusage`, `gitops`, `quota`, `routing`, `coordination`, `capacity`, `hud`, `cost`).
- **Orquestrador Maestro:** autoridade externa independente; não é recriado no SDK.

## Verificação

```bash
make check-all
```

### React distribution

GitHub Packages hosts `@iapro-community/sdk-react`. Authenticate with a
read-only Packages token in your user npm configuration. Set
`@iapro-community:registry=https://npm.pkg.github.com` in the project configuration.
Use the alias `"@iapro/sdk-react": "npm:@iapro-community/sdk-react@0.2.0"`
to retain existing imports. Never commit a token. CI consumers need
`packages: read` and permission to download this package.

Maintainers manually dispatch **Publish tagged React SDK** on main only after
the tag's checks pass. The 0.1.0 backfill changes only distribution metadata
and the non-shipped smoke harness. The uploaded artifact includes a digest,
the source SHA and the exact tarball tested on React 18 and 19.
