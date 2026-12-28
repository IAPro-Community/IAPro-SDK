# Regras de contribuição IAPro SDK

Leia README.md, docs/ARCHITECTURE.md e NOTICE. Preserve fronteiras de domínio, API explícita, testes de conformidade e proveniência. Nunca inclua tokens, contas reais, logs privados ou credenciais. Não introduza imports de Nexus/Calango. Não adicione comportamento de troca automática sem autorização, idempotência e testes. Não invente quotas ou custos. PR com evidência e revisão antes de release. Go 1.23; sem dependências de terceiros neste slice.

Antes de implementar responsabilidade compartilhável ou integrar consumidor, consultar docs/architecture/OWNERSHIP_MATRIX.md, DEPENDENCY_RULES.md, docs/audits/NEXUS_SDK_PARITY.md e docs/migrations/NEXUS_SDK_MIGRATION.md. Gate #36: evidência por símbolo, paridade e revisão; não remover legado antes da substituição validada. Auditoria parcial não autoriza integração.
