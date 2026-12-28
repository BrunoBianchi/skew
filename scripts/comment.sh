#!/usr/bin/env bash
# Cria ou atualiza um único comentário por artefato no pull request.
set -euo pipefail

marker="<!-- releaselab:$NAME -->"
body=$(mktemp)
trap 'rm -f "$body"' EXIT
{
  echo "$marker"
  if [ -f "$REPORT/summary.md" ]; then
    head -c 60000 "$REPORT/summary.md"
  else
    printf '## ReleaseLab: não foi possível testar\n\nVeja o log da etapa.\n'
  fi
  printf '\n\n[Execução](%s)' "$GITHUB_SERVER_URL/$GITHUB_REPOSITORY/actions/runs/$GITHUB_RUN_ID"
  if [ -n "${ARTIFACT_URL:-}" ]; then printf ' · [Relatório completo](%s)' "$ARTIFACT_URL"; fi
  echo
} >"$body"

publish() {
  local id
  id=$(MARKER=$marker gh api "repos/$GITHUB_REPOSITORY/issues/$PR/comments?per_page=100" --paginate \
    --jq '.[] | select(.user.type == "Bot" and (.body | startswith(env.MARKER))) | .id' | head -n 1) || return 1
  if [ -n "$id" ]; then
    gh api -X PATCH "repos/$GITHUB_REPOSITORY/issues/comments/$id" -F "body=@$body" --silent
  else
    gh api -X POST "repos/$GITHUB_REPOSITORY/issues/$PR/comments" -F "body=@$body" --silent
  fi
}

# Em pull requests de forks o token é somente leitura; o resultado continua no resumo da execução.
publish || echo "::notice::Não foi possível comentar no pull request. O resultado está no resumo da execução."
