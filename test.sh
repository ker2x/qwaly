#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"

echo "==> go test ./..."
go test ./...

echo "==> go test -race ./..."
go test -race ./...

echo "==> go vet ./..."
go vet ./...
