#!/usr/bin/env bash
# Gera em dist/ tudo o que uma release publica: o comando, o servidor e os pacotes de Python e de Node.
# Os dois pacotes levam o mesmo comando em Go, já compilado para cada sistema.
set -euo pipefail

version=${1:?informe a versão, como v1.2.3}
[[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "versão inválida: $version" >&2; exit 2; }

cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
rm -rf dist
mkdir -p dist "$work/native"

ldflags="-s -w -X github.com/BrunoBianchi/skew/internal/version.value=$version"
build() { # programa, sistema, arquitetura, destino
  CGO_ENABLED=0 GOOS=$2 GOARCH=$3 go build -trimpath -ldflags "$ldflags" -o "$4" "./cmd/$1"
}

for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  os=${target%/*} arch=${target#*/}
  build releaselab "$os" "$arch" "$work/native/releaselab_${os}_${arch}"
  mkdir "$work/bin"
  cp "$work/native/releaselab_${os}_${arch}" "$work/bin/releaselab"
  tar -C "$work/bin" -czf "dist/releaselab_${os}_${arch}.tar.gz" releaselab
  if [ "$os" = linux ]; then
    build releaselab-api "$os" "$arch" "$work/bin/releaselab-api"
    tar -C "$work/bin" -czf "dist/releaselab-api_${os}_${arch}.tar.gz" releaselab-api
  fi
  rm -r "$work/bin"
done

cp -R sdk/python "$work/python"
cp -R "$work/native" "$work/python/releaselab/native"
echo "__version__ = \"${version#v}\"" > "$work/python/releaselab/_version.py"
python3 -m pip wheel --quiet --no-deps --wheel-dir dist "$work/python" &
wheel=$!

cp -R sdk/node "$work/node"
cp -R "$work/native" "$work/node/native"
(cd "$work/node" && npm pkg set version="${version#v}" && npm pack --silent --pack-destination "$OLDPWD/dist" > /dev/null)
wait "$wheel"

cd dist
sha256sum -- * > "$work/checksums.txt"
mv "$work/checksums.txt" .
cat checksums.txt
