.DEFAULT_GOAL := help
.PHONY: help build build-go build-web install link uninstall test clean

BINARY      := bin/disklens
INSTALL_DIR ?= $(HOME)/.local/bin
VERSION     ?= $(shell git describe --tags --match "v*" 2>/dev/null || echo dev)
COMMIT      ?= $(shell rev=$$(git rev-parse --short HEAD 2>/dev/null); if [ -n "$$rev" ]; then git diff --quiet HEAD 2>/dev/null || rev="$$rev-dirty"; echo "$$rev"; else echo none; fi)
BUILD_DATE  ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
LDFLAGS      = -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(BUILD_DATE)

help: ## 显示帮助信息
	@echo "用法: make <target>"
	@echo ""
	@echo "可用命令:"
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-12s %s\n", $$1, $$2}' $(MAKEFILE_LIST)
	@echo ""
	@echo "常用变量:"
	@echo "  INSTALL_DIR  安装目录（当前: $(INSTALL_DIR)）"

build: build-web build-go ## 构建前端静态资源与 Go 二进制

build-web: ## 构建前端并同步至 internal/server/dist/
	cd web && pnpm install --frozen-lockfile && pnpm run build
	rm -rf internal/server/dist/*
	cp -R web/dist/* internal/server/dist/

build-go: ## 仅构建 Go 二进制（bin/disklens）
	@mkdir -p bin
	CGO_ENABLED=1 go build -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/disklens

install: build ## 构建并安装到 INSTALL_DIR
	@mkdir -p "$(INSTALL_DIR)"
	install -m 0755 $(BINARY) "$(INSTALL_DIR)/disklens"

link: build ## 构建并软链到 INSTALL_DIR（开发期推荐）
	@mkdir -p "$(INSTALL_DIR)"
	ln -sf "$(CURDIR)/$(BINARY)" "$(INSTALL_DIR)/disklens"

uninstall: ## 从 INSTALL_DIR 卸载 disklens
	rm -f "$(INSTALL_DIR)/disklens"

test: ## 运行全部 Go 测试
	CGO_ENABLED=1 go test -v ./...

clean: ## 清理构建产物（bin/、dist/）
	rm -rf bin/ dist/
