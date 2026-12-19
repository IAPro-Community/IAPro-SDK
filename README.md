# IAPro SDK

Bibliotecas de infraestrutura de IA compartilhadas por Nexus, Calango e futuros produtos IAPro. Produtos, dados, políticas de negócio e releases continuam independentes.

**Status:** pré-alpha, extração incremental. Não é uma release certificada nem uma aplicação executável.

## Objetivos

- Uma implementação canônica de contratos de providers, classificação de falhas, quotas, seleção e troca segura de contas, runtime, coordenação entre agentes e projeções AI Control/HUD.
- Reutilização com versões pinadas, testes de conformidade comuns e adapters de host.
- Sem dependência de Nexus ou Calango, sem serviço central obrigatório e sem compartilhamento implícito de credenciais ou banco.

## Plano

- [Nexus #235](https://github.com/IAPro-Community/nexus/issues/235): extração e integração, Lane 03.
- [Calango #128](https://github.com/IAPro-Community/calango/issues/128): consumo incremental.
- Consulte a documentação de arquitetura e procedência para limites e gates antes de publicar uma versão.

A base inicial é deliberadamente pequena. Módulos não implementados não devem ser anunciados como disponíveis.

## Implementação atual (pré-alpha)

| Pacote | Escopo |
|---|---|
| model / classifier / quota | Tipos, classificação de falhas e elegibilidade |
| providers/spec | Contratos de sete CLIs e goldens; metadados de flags não são autorização de execução |
| providers/parsers | Normalização de respostas Claude/Gemini/Codex já obtidas pelo host |
| providers | Contratos de adapters, catálogo de modelos com fonte e escopo, cache de quota por identidade, execução Codex/Gemini/Claude, runtime OpenCode experimental opt-in, contador monotônico de uso e transporte RPC Codex com launch autorizado |
| providers/conformance | Vocabulário de desfecho e gate de cadeia compartilhado; asserções reutilizáveis pelos adapters dos hosts |
| runtime | Descoberta de binários e ambiente com isolamento de variáveis Windows |
| routing | Gate de fallback e transições de handoff; execução, CAS e evidência pertencem ao host |
| coordination | Envelope, admissão idempotente, limites, lineage e resolução; host persiste sob transação |
| capacity | Thresholds, projeção de observações por identidade e transições |
| hud | DTOs e seleção de foco, sem probe |
| cost | Projeção de evidência reportada/equivalente/inferida/desconhecida e validação de orçamento consultiva |
| gitops | Git/worktree observations, admitted local index/checkout operations, advisory commit groups, branch and sync suggestions; host owns authorization and model dispatch |
| lease | Coordenação por CAS/fencing; stores em memória e em arquivo local; o host escolhe o opt-in e impõe o fence no ponto de efeito |
| ui/react | AI Control, ProviderCard, CostPanel, HUD e ProviderManager controlado; pacote privado até revisão de release |

`go test ./...`, `go vet ./...`. Não utilizar flags de bypass de aprovação extraídas dos contratos como política de execução. Autorização, reservas de orçamento e segurança permanecem no host. `lease.FileStore` é uma opção para processos do mesmo usuário no mesmo host e só coordena participantes que compartilham o diretório; não substitui a terminação do processo anterior, nem oferece fencing dentro do provider. Adapters completos, transações de handoff, integração dos consumidores e UI ainda são gates em aberto.

`cost.ProjectEvidence` accepts host-owned observations. It keeps provider-reported, API-equivalent estimated, inferred, and unclassified amounts separate; missing cost and token values remain unknown (`nil`). It returns aggregate totals only: the host retains source rows and attribution, groups the ledger, and calls the projection for each scope. The SDK does not own the ledger, invoice interpretation, budget limits, anomaly policy, or atomic reservation.

## Matriz de evidência (não é certificação de produção)

| Provider | Specs/discovery | Parser quota | Execução estruturada | Auth/refresh e sessão real |
|---|---|---|---|---|
| Codex | fixtures | parser e RPC via host | runtime JSONL e fixture subprocesso | login status + atribuição local; homologação pendente |
| Claude | fixtures | parser | runtime stream-json (single-shot novo) e fixture subprocesso | pendente |
| Gemini | fixtures | parser | runtime stream-json e fixture subprocesso | pendente |
| AGY | fixtures | pendente | pendente | pendente |
| OpenCode | fixtures | não comprovado | parser JSONL e fresh exec experimental; exige verificador terminal do host | pendente; não habilitado automaticamente |
| Cursor | fixtures | não comprovado | pendente | pendente |

A integração do Calango requer versão pinada com checksums, CI e revisão do host; não anunciar SDK estável nem ativar handoff automático até validar persistência, credenciais e efeitos reais. A migração do Nexus foi explicitamente adiada pelo mantenedor.

### Provider Manager (candidate; not integrated)

The lifecycle, policy-filtered catalog and verified execution/resume service use explicit host ports. See docs/ARCHITECTURE.md. No automatic provider activation, login, installer, credential migration or shared database is introduced. Independent review and consumer adoption are required before claiming feature parity.
