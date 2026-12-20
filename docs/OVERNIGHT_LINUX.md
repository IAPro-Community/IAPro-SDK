# IAPro-SDK • execução Linux conjunta

Usar o [plano único do Calango](https://github.com/IAPro-Community/calango/blob/7f3a740b466098c51c31d878b46a1d86a453253e/DEV/overnight/GOAL.md) e o [inventário dos dois repositórios](https://github.com/IAPro-Community/calango/blob/7f3a740b466098c51c31d878b46a1d86a453253e/DEV/overnight/INVENTORY.md). O clone irmão do Calango contém o instalador e o executor. Não criar outro goal.

Base SDK 3152b57f648de0681808d83dc87413091520085d. Nesta branch integration/overnight-linux validar Go 1.23, 1.25 e 1.26, race, React e contratos do consumidor. Preservar compatibilidade, autoria, NOTICE e segurança de AGENTS.md. Publicar mudanças de código do SDK antes do pin do host. Não mover main nem importar Calango ou Nexus. Não atualizar o pin somente por causa deste documento.

## Checkpoint histórico da extração inicial

- Integrado o recorte de argumentos do PR #41, preservando os commits originais: vetores de alias permanecem atômicos e argumentos após `--` são literais.
- Corrigida a fixture de diretório inseguro para aplicar `chmod 0755` explicitamente; `mkdir` sozinho era filtrado pelo umask privado do executor. A validação de permissões de produção não foi alterada.
- Prova local: `go test -race -count=1 ./providers/spec ./lease` passou no Linux com Go 1.26.12; lease também passou sob umask 077. Compatibilidade completa e integração do consumidor ainda em execução; não é homologação de provider real.

## Ralph — correção de capacidade de discovery

O limite de probes de versão agora conta runners ativos, inclusive os de gerações invalidadas, em vez de contar apenas o mapa de coalescing. O defeito foi reproduzido antes da correção: com 256 probes ainda ativos, `Invalidate` permitia iniciar o 257º; o mesmo ocorria com waiters cancelados. Regressões determinísticas cobrem recusa enquanto a geração antiga continua ativa, recuperação dos slots e preservação do cache novo quando o resultado antigo termina.

Vet e testes completos passaram no Linux com Go 1.23/1.25; vet e a suíte completa com race passaram no Go 1.26 após a limpeza dos arquivos alterados. Um smoke descartável executou um CLI real, comprovou reutilização do resultado e uma nova execução após invalidar, sem credenciais. Revisão independente aprovou a correção por inspeção; isso não declara homologação de provider real, paridade integral ou conclusão da issue13.

A arquitetura distingue agora as seções históricas dos runtimes posteriores. Publicar esse código na branch de trabalho antes de eventual pin exato no consumidor; sem promover main, criar tag ou release por este checkpoint.

## Ralph — lifecycle non-turn compartilhado

A proposta4 do consumidor tinha dois caminhos ainda locais: login status e app-server de quota. `process.Start`/`Command.Wait` agora centralizam o mesmo lifecycle do runner de turno; variantes Codex WithOptions e `DedicatedQuotaConfig.ProcessOptions` alcançam ambos. Defaults públicos existentes foram preservados. Grupo solicitado não degrada silenciosamente em limpeza só do filho direto quando o job Windows falha ou a plataforma não suporta o recurso.

Antes da capacidade nova, três provas reais mostraram o descendente ainda servindo após cancelamento/Close nos caminhos sem opção. Solicitando explicitamente `ProcessGroup:true`, login, Close concorrente e RPC pendente cancelado passam sem mudar seus asserts de término. Vet/test completos Linux Go1.23/1.25 e vet/race completos Go1.26 passaram; os testes Windows novos compilaram por crosscompile, o que não é execução Windows. Smoke descartável também passou com printf real, app-server stdio local sintético e exit7 corretamente classificado como pós-despacho, em HOME isolado e sem credenciais.

O consumidor foi migrado experimentalmente em workspace privado: disponibilidade, autenticação de quota e app-server usam opções SDK com os launch/env/HOME/dir autorizados; não resta mecânica local de grupo de processos de produção no harness Codex. A suíte inteira do harness, incluindo os três caminhos com descendentes reais e liberação do lock após cancelamento, passou com race. Isso ainda é prova experimental: publicação SDK precede o pin remoto definitivo, que será verificado separadamente. Main, releases, Nexus e instaladores anteriores permanecem inalterados; não declarar paridade36 ou provider real por esses resultados.

A primeira CI nativa do headf80482b passou Linux/macOS, compatibilidade, consumer-pin, React e análise, mas falhou nas três novas provas Windows. A leitura de `syscall/zerrors_windows.go` identificou um erro da fixture: `syscall.ECONNREFUSED` é um valor sintético de aplicação nessa plataforma, diferente do Winsock10061 retornado pela rede. O helper agora reconhece o código nativo e conserva a exigência de conexão recusada, prontidão, cancelamento, término e os mesmos prazos; a mensagem de falha também registra o último erro real em vez de afirmar liveness não observada. Não houve mudança de runtime para esconder a falha. Regressões Linux e compilação Windows passaram; execução Windows do head corrigido ainda é gate obrigatório, não um verde presumido.

## Evidência posterior — CI5ba e pin remoto do consumidor

O head corrigido `5ba01c737781893c62fb7bad732a84ef9c2211e5` passou as execuções [push50572718039](https://github.com/IAPro-Community/IAPro-SDK/actions/runs/50572718039), [PR50572720792](https://github.com/IAPro-Community/IAPro-SDK/actions/runs/50572720792) e [análise50572717986](https://github.com/IAPro-Community/IAPro-SDK/actions/runs/50572717986). Windows/macOS executaram vet/test; Linux executou race. Race Windows foi skipped pela condição preexistente do workflow, não foi comprovado.

Calango resolveu `v0.0.0-20261220025351-5ba01c737781` do módulo remoto, sem replace/workspace, com `go mod verify` aprovado. O smoke com daemon, cliente TS e SDK reais contém24checks (não25), usando CLI e metadados npm privados sintéticos. O host também passou Go-race e quality consolidados; publicação/pacotes do host têm evidência e SHAs próprios. Essa prova não certifica provider real, paridade integral36 ou promoção de main.

## Windows — término quando o owner do job desaparece

A CI Calango332 no par5a3/81df passou instalação, verificação legal e reinstalação NSIS com cofre preservado, mas falhou ao remover o diretório Maestro ainda usado por um processo após `Stop-Process -Force`. O job já era criado/armado, porém não habilitava `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`: terminar o owner não executa seu Cancel/defer Go e fechar aquele job não encerrava seus membros.

O SDK agora configura essa flag antes de Start, com handle não herdável, recusando o lançamento se SetInformationJobObject falhar. Wait normal encerra os descendentes Windows restantes ao fechar o job; morte do owner também fecha seu último handle. Não muda opções default, autorização do host ou a garantia POSIX de morte abrupta. O ABI foi conferido para112bytes em32bits e144 em64bits, sem nova dependência.

Duas regressões observam processos reais ativos antes da transição: CLI que termina normalmente deixando descendente e owner terminado sem cleanup Go, com CLI e neto. O job externo usado como fence de cleanup fica aberto durante as asserções. Testes/vet completos Linux Go1.23/1.25, vet/race1.26 e compilação Windows386/amd64/arm64 passaram; Go1.23 também compilou os testes Windowsamd64. Revisão independente por inspeção APPROVE. **Execução Windows do novo commit e repetição do cenário NSIS ainda pendentes**, não substituídas por crosscompile.
