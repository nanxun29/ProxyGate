# 多阶段构建：前端 → Go 单二进制 → 精简运行镜像
#
# 最终镜像仅包含可执行文件、CA 证书与时区数据，不包含 Node.js、Go 工具链或 Caddy。
#
# 交叉编译说明：node 与 go 阶段都固定在构建机架构（BUILDPLATFORM），
# 通过 TARGETOS/TARGETARCH 直接产出目标架构的二进制，因此构建 linux/arm64
# 镜像不需要 QEMU 模拟，多架构 CI 构建速度快很多。

FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /app/web
# 固定 pnpm 版本，避免 corepack 在 CI 里挑到不确定的版本
RUN corepack enable && corepack prepare pnpm@11.5.0 --activate
COPY web/package.json web/pnpm-lock.yaml* web/.npmrc* ./
# --ignore-scripts：pnpm 11 遇到被忽略的依赖构建脚本会以退出码 1 结束，
# 而这里唯一需要脚本的 esbuild 通过 optionalDependencies 提供平台二进制，跳过脚本不影响构建。
RUN pnpm install --ignore-scripts --config.confirmModulesPurge=false
COPY web/ ./
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# 用前端构建产物覆盖占位资源，使其被 go:embed 内嵌。
# 注意：/app/web/dist 属于上一个构建阶段，必须用 COPY --from 跨阶段拷贝，
# 不能在 RUN 里用 cp（此时工作容器里并没有 /app 目录）。
RUN rm -rf internal/web/dist
COPY --from=web /app/web/dist/ ./internal/web/dist/

ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_TIME=unknown
RUN GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath \
    -ldflags "-s -w \
      -X 'proxygate/internal/version.Version=${VERSION}' \
      -X 'proxygate/internal/version.Commit=${COMMIT}' \
      -X 'proxygate/internal/version.BuildTime=${BUILD_TIME}'" \
    -o /out/proxygate ./cmd/proxygate

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata su-exec \
    && addgroup -g 10001 -S proxygate \
    && adduser -u 10001 -S -G proxygate -h /data proxygate \
    && mkdir -p /data \
    && chown -R proxygate:proxygate /data
COPY --from=build /out/proxygate /usr/local/bin/proxygate
COPY deploy/docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
RUN chmod +x /usr/local/bin/docker-entrypoint.sh
WORKDIR /data
# 80/443 为代理入口，8080 为管理面板
EXPOSE 80 443 8080
VOLUME ["/data"]
# 以 root 进入 → 修正挂载目录属主 → 降权到 uid 10001 运行（见 docker-entrypoint.sh）
ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
CMD ["-data-dir", "/data", "-admin-addr", "0.0.0.0:8080"]
