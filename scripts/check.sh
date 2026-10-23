#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
command -v go >/dev/null 2>&1 || { echo '缺少 Go 工具链' >&2; exit 1; }
command -v npm >/dev/null 2>&1 || { echo '缺少 npm 工具链' >&2; exit 1; }
(cd backend && test -z "$(gofmt -l .)" && go vet ./... && go test ./... -count=1)
(cd frontend && npm run build)
git diff --check
