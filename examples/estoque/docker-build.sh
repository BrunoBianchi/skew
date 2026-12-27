#!/bin/sh
set -eu
cd "$(dirname "$0")"
docker build --build-arg VERSAO=v1 --tag estoque-web:2.3.0 .
docker build --build-arg VERSAO=v2 --tag estoque-web:2.4.0 .
