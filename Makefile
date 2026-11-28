APP      := proxygate
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT   ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
BUILT_AT ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
GO       ?= go
PNPM     ?= pnpm

LDFLAGS := -s -w \
	-X 'proxygate/internal/version.Version=$(VERSION)' \
	-X 'proxygate/internal/version.Commit=$(COMMIT)' \
	-X 'proxygate/internal/version.BuildTime=$(BUILT_AT)'

.DEFAULT_GOAL : help

.PHONY: help
help: ## 显示可用目标
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

.PHONY: web
web: ## 构建前端并复制到 internal/web/dist（供 go:embed 内嵌）
	cd web && $(PNPM) install --config.confirmModulesPurge=false
	cd web && $(PNPM) build
	rm -rf internal/web/dist
	cp -r web/dist internal/web/dist
	@echo "前端产物已复制到 internal/web/dist"

.PHONY: build
build: web ## 构建单二进制（当前平台）
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(APP) ./cmd/proxygate
	@ls -lh $(APP)

.PHONY: build-go
build-go: ## 仅编译 Go（不重新构建前端，需 internal/web/dist 已存在）
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(APP) ./cmd/proxygate

.PHONY: build-all
build-all: web ## 交叉编译 Linux amd64 / arm64
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/$(APP)-linux-amd64 ./cmd/proxygate
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/$(APP)-linux-arm64 ./cmd/proxygate
	@ls -lh dist/

.PHONY: dev
dev: ## 本地开发：管理面板 18080，代理 8081/8443（不影响 80/443）
	PROXYGATE_DATA_DIR=./data-dev \
	PROXYGATE_HTTP_ADDR=0.0.0.0:8081 \
	PROXYGATE_HTTPS_ADDR=0.0.0.0:8443 \
	PROXYGATE_ADMIN_ADDR=127.0.0.1:18080 \
	$(GO) run ./cmd/proxygate

.PHONY: dev-web
dev-web: ## 前端开发服务器（8000，代理到 8080）
	cd web && PROXYGATE_ADMIN_TARGET=http://127.0.0.1:8080 $(PNPM) dev

.PHONY: test
test: ## 运行后端单元测试
	$(GO) test ./... -count=1

.PHONY: vet
vet: ## 静态检查
	$(GO) vet ./...

.PHONY: smoke
smoke: ## 对已运行的开发实例执行端到端验收脚本
	bash scripts/smoke.sh

.PHONY: docker
docker: ## 构建 Docker 镜像
	docker build -t $(APP):$(VERSION) .

.PHONY: clean
clean: ## 清理构建产物（不删除数据目录）
	rm -rf $(APP) dist web/dist
	@echo "已清理构建产物；数据目录 data/ 与 data-dev/ 未删除"
