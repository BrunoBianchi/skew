@AGENTS.md

## No Claude Code

- Antes de dizer que uma mudança está pronta, use a skill `check-changes`.
- Em mudanças no motor, no servidor, nos workflows ou no agente, peça uma revisão ao subagente `invariant-reviewer`.
- O plugin que os usuários instalam mora em `agent/`. Para usá-lo daqui, com as mudanças locais:
  `claude --plugin-dir agent`. O servidor MCP dele precisa do `releaselab` no `PATH`.
- Os textos em `agent/skills` e `agent/agents` são lidos por quem usa o plugin e pelo agente em Python. Não cite neles
  arquivos deste repositório: eles não existem na máquina de quem instala.
