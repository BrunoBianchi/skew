---
type: llm
focus: last_message
weight: 1
---

The deploy.yml shown in the answer blocks the deploy when the transition test fails: it has no `continue-on-error` and no `if: always()`.
