#!/usr/bin/env bash
# Instala os pacotes de dist/ em projetos novos, como faria quem os usa, e confere que os dois encontram a regressão.
set -euo pipefail

cd "$(dirname "$0")/.."
root=$PWD
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

python() {
  mkdir "$work/python" && cd "$work/python"
  cp -R "$root"/examples/agenda/{app.py,releaselab.yml,requirements.txt,tests} .
  python3 -m venv .venv
  .venv/bin/pip install -q "$root"/dist/releaselab-*.whl -r requirements.txt mypy
  .venv/bin/releaselab version

  # Na suíte normal, a fixture existe e a troca de versão não faz nada.
  echo 'def test(release): release.switch_to("B"); assert not release.active' > test_fora.py
  .venv/bin/python -m pytest -q test_fora.py

  cat > verificar.py <<'PY'
import releaselab
from releaselab.types import Report

report: Report = releaselab.run("releaselab.yml", transition=None)
event = report["scenarios"][0]["divergence"]["event"]
assert (report["verdict"], report["approved"], event["status"]) == ("TRANSITION_REGRESSION", False, 401), report
PY
  .venv/bin/mypy --strict verificar.py
  .venv/bin/python verificar.py
}

node() {
  mkdir "$work/node" && cd "$work/node"
  cp -R "$root"/examples/{estoque,tests,playwright.config.ts} .
  echo '{"private": true}' > package.json
  npm install --silent --no-audit --no-fund "$root"/dist/releaselab-*.tgz typescript @types/node \
    "@playwright/test@$(cd "$root/examples" && npm pkg get 'devDependencies.@playwright/test' | tr -d '"')"
  npx releaselab version

  cat > verificar.ts <<'TS'
import { run, type Report } from 'releaselab';

run({ config: 'estoque/releaselab.yml' }).then((report: Report) => {
  const status = report.scenarios[0].divergence?.event.status;
  if (report.verdict !== 'TRANSITION_REGRESSION' || report.approved || status !== 400) {
    console.error(JSON.stringify(report));
    process.exit(1);
  }
});
TS
  npx tsc --strict --module commonjs --target es2022 --types node --skipLibCheck false verificar.ts tests/pedido.spec.ts --outDir saida
  command node saida/verificar.js
}

# Os dois são independentes; cada um escreve no próprio registro para as saídas não se misturarem.
(python) > "$work/python.log" 2>&1 & first=$!
(node) > "$work/node.log" 2>&1 & second=$!
failed=0
wait "$first" || failed=1
wait "$second" || failed=1
echo "--- Python"; cat "$work/python.log"
echo "--- Node.js"; cat "$work/node.log"
exit "$failed"
