---
max_turns: 20
timeout_seconds: 300
allowed_tools: [Read, Glob, Grep, Skill, Write, Edit]
---

todo dia de deploy chove chamado: o cliente clica em Relatórios no menu e não acontece nada, aí dá F5 e volta ao
normal. no sentry aparece "Failed to fetch dynamically imported module:
https://app.lojaexemplo.com/assets/relatorios-BFOQR6uh.js". é um SPA em vite no S3 com cloudfront, e o deploy faz

    npm run build
    aws s3 sync dist s3://app-lojaexemplo --delete
    aws cloudfront create-invalidation --distribution-id E123 --paths "/*"

o que está acontecendo e como eu resolvo de vez?
