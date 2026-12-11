.DEFAULT_GOAL := help
.PHONY: help build build-go build-web install install-skill install-all link uninstall test clean

BINARY            := bin/disklens
INSTALL_DIR       ?= $(HOME)/.local/bin
SKILL_SRC         := skills/disklens/SKILL.md
SKILL_DIRS        ?= $(HOME)/.agents/skills/disklens
SKILL_MODE        ?= copy
SKILL_SYNC_CMD    ?=
SKILL_CHECK_PATHS ?= $(HOME)/.agents/skills/disklens/SKILL.md $(HOME)/.claude/skills/disklens/SKILL.md $(HOME)/.codex/skills/disklens/SKILL.md $(HOME)/.cursor/skills/disklens/SKILL.md $(HOME)/.skills-manager/skills/disklens/SKILL.md
VERSION           ?= $(shell git describe --tags --match "v*" 2>/dev/null || echo dev)
COMMIT            ?= $(shell rev=$$(git rev-parse --short HEAD 2>/dev/null); if [ -n "$$rev" ]; then git diff --quiet HEAD 2>/dev/null || rev="$$rev-dirty"; echo "$$rev"; else echo none; fi)
BUILD_DATE        ?= $(shell date -u +"%Y-%m-%dT%H:%M:%SZ")
LDFLAGS            = -s -w -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.date=$(BUILD_DATE)

-include Makefile.local

help: ## 显示帮助信息
	@echo "用法: make <target>"
	@echo ""
	@echo "可用命令:"
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-15s %s\n", $$1, $$2}' $(MAKEFILE_LIST)
	@echo ""
	@echo "常用变量（可在命令行或未入仓的 Makefile.local 中覆盖）:"
	@echo "  INSTALL_DIR     CLI 安装目录（当前: $(INSTALL_DIR)）"
	@echo "  SKILL_DIRS      Skill 同步目录列表，空格分隔（当前: $(SKILL_DIRS)）"
	@echo "  SKILL_MODE      Skill 同步方式：copy | link（当前: $(SKILL_MODE)）"
	@echo "  SKILL_SYNC_CMD  自定义 Skill 同步命令（非空时替代默认目录同步）"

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

SKILL_ENV = INSTALL_DIR="$(INSTALL_DIR)" BINARY="$(CURDIR)/$(BINARY)" \
	SKILL_SRC="$(CURDIR)/$(SKILL_SRC)" SKILL_DIRS="$(SKILL_DIRS)" \
	SKILL_MODE="$(SKILL_MODE)" SKILL_CHECK_PATHS="$(SKILL_CHECK_PATHS)"

install-skill: ## 同步本地 Skill（支持 SKILL_DIRS/SKILL_MODE 或自定义 SKILL_SYNC_CMD）
ifneq ($(strip $(SKILL_SYNC_CMD)),)
	@echo "执行自定义 Skill 同步命令..."
	$(SKILL_SYNC_CMD)
	@$(SKILL_ENV) sh ./scripts/install-skill.sh --check-only
else
	@$(SKILL_ENV) sh ./scripts/install-skill.sh
endif

install-all: install install-skill ## 构建安装 CLI、同步本地 Skill 并做漂移巡检
	@"$(INSTALL_DIR)/disklens" --version

link: build ## 构建并软链到 INSTALL_DIR（开发期推荐）
	@mkdir -p "$(INSTALL_DIR)"
	ln -sf "$(CURDIR)/$(BINARY)" "$(INSTALL_DIR)/disklens"

uninstall: ## 从 INSTALL_DIR 卸载 disklens
	rm -f "$(INSTALL_DIR)/disklens"

test: ## 运行全部 Go 测试
	CGO_ENABLED=1 go test -v ./...

clean: ## 清理构建产物（bin/、dist/）
	rm -rf bin/ dist/
