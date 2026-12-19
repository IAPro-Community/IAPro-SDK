# IAPro-SDK • execução Linux conjunta

Usar o [plano único do Calango](https://github.com/IAPro-Community/calango/blob/7f3a740b466098c51c31d878b46a1d86a453253e/DEV/overnight/GOAL.md) e o [inventário dos dois repositórios](https://github.com/IAPro-Community/calango/blob/7f3a740b466098c51c31d878b46a1d86a453253e/DEV/overnight/INVENTORY.md). O clone irmão do Calango contém o instalador e o executor. Não criar outro goal.

Base SDK 3152b57f648de0681808d83dc87413091520085d. Nesta branch integration/overnight-linux validar Go 1.23, 1.25 e 1.26, race, React e contratos do consumidor. Preservar compatibilidade, autoria, NOTICE e segurança de AGENTS.md. Publicar mudanças de código do SDK antes do pin do host. Não mover main nem importar Calango ou Nexus. Não atualizar o pin somente por causa deste documento.

## Checkpoint técnico

- Integrado o recorte de argumentos do PR #41, preservando os commits originais: vetores de alias permanecem atômicos e argumentos após `--` são literais.
- Corrigida a fixture de diretório inseguro para aplicar `chmod 0755` explicitamente; `mkdir` sozinho era filtrado pelo umask privado do executor. A validação de permissões de produção não foi alterada.
- Prova local: `go test -race -count=1 ./providers/spec ./lease` passou no Linux com Go 1.26.12; lease também passou sob umask 077. Compatibilidade completa e integração do consumidor ainda em execução; não é homologação de provider real.
