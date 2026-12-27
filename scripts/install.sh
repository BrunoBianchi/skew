#!/usr/bin/env bash
# Instala o releaselab na pasta indicada: baixa o binário da release ou, fora de uma release, compila.
set -euo pipefail

dest=$1
source_dir=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$dest"

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$(uname -m)" in
  x86_64 | amd64) arch=amd64 ;;
  arm64 | aarch64) arch=arm64 ;;
  *) arch=$(uname -m) ;;
esac

ref=${ACTION_REF:-}
if [[ $ref =~ ^v[0-9]+\.[0-9]+\.[0-9]+ && -n ${ACTION_REPOSITORY:-} ]]; then
  file="releaselab_${os}_${arch}.tar.gz"
  url="${GITHUB_SERVER_URL:-https://github.com}/$ACTION_REPOSITORY/releases/download/$ref"
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  if curl -fsSL --retry 3 -o "$tmp/$file" "$url/$file" && curl -fsSL --retry 3 -o "$tmp/checksums.txt" "$url/checksums.txt"; then
    # Uma soma que não confere encerra a instalação: não há alternativa segura.
    (cd "$tmp" && grep "  $file\$" checksums.txt | if command -v sha256sum >/dev/null; then sha256sum -c -; else shasum -a 256 -c -; fi)
    tar -xzf "$tmp/$file" -C "$dest" releaselab
    "$dest/releaselab" version
    exit 0
  fi
  echo "não há binário para $ref ($os/$arch); compilando"
fi

if ! command -v go >/dev/null; then
  echo "::error::Go não encontrado. Use uma versão publicada da action (vX.Y.Z) ou adicione actions/setup-go."
  exit 1
fi
(cd "$source_dir" && go build -o "$dest/releaselab" ./cmd/releaselab)
"$dest/releaselab" version
