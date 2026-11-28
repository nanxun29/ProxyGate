#!/usr/bin/env bash
# 一键构建：前端 → 内嵌 → 交叉编译 Linux amd64/arm64
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo dev)}"
COMMIT="${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo none)}"
BUILD_TIME="${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"

echo "==> 构建前端 (version=$VERSION)"
(cd web && pnpm install --config.confirmModulesPurge=false)
(cd web && pnpm build)
rm -rf internal/web/dist
cp -r web/dist internal/web/dist

LDFLAGS="-s -w \
  -X 'proxygate/internal/version.Version=${VERSION}' \
  -X 'proxygate/internal/version.Commit=${COMMIT}' \
  -X 'proxygate/internal/version.BuildTime=${BUILD_TIME}'"

mkdir -p dist
for arch in amd64 arm64; do
  echo "==> 编译 linux/${arch}"
  CGO_ENABLED=0 GOOS=linux GOARCH="${arch}" go build -trimpath -ldflags "${LDFLAGS}" \
    -o "dist/proxygate-linux-${arch}" ./cmd/proxygate
done

ls -lh dist/
