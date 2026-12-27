---
max_turns: 20
timeout_seconds: 300
allowed_tools: [Read, Glob, Grep, Skill, Write, Edit]
---

o teste de formatPrice quebrou depois que atualizei o node pra 22 no CI: espera "R$ 1.234,50" e recebe a mesma coisa,
visualmente igual. o que é e como arrumo? o código está em src/price.js e o teste em src/price.test.js

Input files: package.json, src/price.js, src/price.test.js
