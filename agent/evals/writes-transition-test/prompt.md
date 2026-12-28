---
max_turns: 20
timeout_seconds: 300
allowed_tools: [Read, Glob, Grep, Skill, Write, Edit]
---

quero saber se o deploy da v2 quebra quem está com a tela de pedido aberta. a v1, que está no ar, está em v1/ e a v2
em v2/, as duas sobem com `node server.js` e escutam na PORT. usa o releaselab: escreve o releaselab.yml e o teste
em playwright na pasta tests/. não precisa rodar, aqui não tem navegador nem o comando instalado. no fim, cola na
resposta os dois arquivos inteiros pra eu conferir.

Input files: package.json, v1/server.js, v2/server.js
