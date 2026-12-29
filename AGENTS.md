# IAPro SDK — Instruções para Agentes

- Mantenha `go 1.23.0` como versão mínima no `go.mod`; o CI valida `1.23.x`, `1.25.x` e `1.26.x`.
- Dependências Go externas aprovadas (ver `NOTICE`): `github.com/coder/websocket` (ISC, restrita a `remoteconnect/wsadapter`), `github.com/creack/pty` (MIT, restrita a `ospty`) e `golang.org/x/sys/unix` (BSD-3-Clause, apenas em `ospty` no macOS). O núcleo (`model`, `classifier`, `cooldown`, `quota`, `capacity`, `cost`, `routing`, `coordination`, `skillscan`, `gitops`, `lease`) permanece stdlib-only.
- Nunca importe `IAPro-Community/nexus` ou `IAPro-Community/calango`, nem inclua IDs/domínios de deploy de produção (`architecture/dependencies_test.go`).
- Sem banco compartilhado, serviço central obrigatório ou cópia de credenciais. Regras de negócio, persistência e autorização pertencem ao host.
- Padrão de licenciamento do ecossistema: **MIT** no SDK, compatível com **Apache-2.0** (Nexus) e **AGPL-3.0** (Calango, apenas como consumidor). Nunca copie código AGPL-3.0 para o SDK.
- Ao alterar DTOs em `hud/` ou `ui/react/`, mantenha `schemas/hud-cost-v1.json` sincronizado (`go test ./hud`).
