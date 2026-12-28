#!/usr/bin/env bash
# Instala as dependências dos testes e o navegador, conforme a linguagem dos testes em $CONFIG.
# $INSTALL, se houver, substitui a instalação das dependências do projeto.
set -euo pipefail

root=$PWD
cd "$DIRECTORY"

has_lock() { [ -f "$1" ] || [ -f "$root/$1" ]; }

# A aplicação também pode precisar do gerenciador de pacotes na hora do build.
for manager in pnpm yarn; do
  lock=yarn.lock
  if [ "$manager" = pnpm ]; then lock=pnpm-lock.yaml; fi
  if has_lock "$lock" && ! command -v "$manager" >/dev/null; then corepack enable "$manager"; fi
done

if [ -n "${INSTALL:-}" ]; then bash -c "$INSTALL"; fi

if grep -Eq '\btest:[^#]*\.py\b' "$root/$CONFIG"; then
  if [ -z "${INSTALL:-}" ]; then
    python3 -m venv .venv
    files=()
    for file in requirements.txt requirements-dev.txt requirements-test.txt; do
      if [ -f "$file" ]; then files+=(-r "$file"); fi
    done
    if [ ${#files[@]} -gt 0 ]; then
      .venv/bin/pip install -q "${files[@]}"
    elif [ -f pyproject.toml ] || [ -f setup.py ]; then
      .venv/bin/pip install -q .
    fi
  fi
  python=python3
  if [ -x .venv/bin/python ]; then python=.venv/bin/python; fi
  "$python" -c 'import pytest_playwright' 2>/dev/null || "$python" -m pip install -q pytest-playwright
  "$python" -m playwright install --with-deps chromium
fi

if grep -E '\btest:' "$root/$CONFIG" | grep -Ev '\.py\b' > /dev/null; then
  if [ -z "${INSTALL:-}" ]; then
    if has_lock pnpm-lock.yaml; then
      pnpm install --frozen-lockfile
    elif has_lock yarn.lock; then
      yarn install --frozen-lockfile
    elif has_lock package-lock.json; then
      npm ci
    else
      npm install --no-package-lock
    fi
  fi
  # Sem o Playwright declarado, ele entra só nesta máquina: o package.json volta a ser o do commit.
  if ! node -e 'require.resolve("@playwright/test")' 2>/dev/null; then
    if has_lock pnpm-lock.yaml; then
      pnpm add -D @playwright/test && git -C "$root" restore .
    else
      npm install --no-save @playwright/test
    fi
  fi
  npx playwright install --with-deps chromium
fi
