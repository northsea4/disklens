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

install-skill: ## 同步本地 Skill（支持 SKILL_DIRS/SKILL_MODE 或自定义 SKILL_SYNC_CMD）
ifneq ($(strip $(SKILL_SYNC_CMD)),)
	@echo "执行自定义 Skill 同步命令..."
	$(SKILL_SYNC_CMD)
else
	@case "$(SKILL_MODE)" in \
		copy|link) ;; \
		*) echo "错误: SKILL_MODE 仅支持 copy 或 link（当前: $(SKILL_MODE)）" >&2; exit 1 ;; \
	esac; \
	if [ -x "$(INSTALL_DIR)/disklens" ]; then \
		BIN="$(INSTALL_DIR)/disklens"; \
	elif [ -x "$(CURDIR)/$(BINARY)" ]; then \
		BIN="$(CURDIR)/$(BINARY)"; \
	else \
		BIN=""; \
	fi; \
	for dir in $(SKILL_DIRS); do \
		mkdir -p "$$dir"; \
		if [ "$(SKILL_MODE)" = "link" ]; then \
			ln -sf "$(CURDIR)/$(SKILL_SRC)" "$$dir/SKILL.md"; \
			echo "已软链 Skill: $$dir/SKILL.md -> $(CURDIR)/$(SKILL_SRC)"; \
		else \
			rm -f "$$dir/SKILL.md"; \
			install -m 0644 "$(SKILL_SRC)" "$$dir/SKILL.md"; \
			echo "已复制 Skill: $$dir/SKILL.md"; \
		fi; \
		if [ -n "$$BIN" ]; then \
			"$$BIN" skill check "$$dir/SKILL.md"; \
		fi; \
	done
endif
	@if [ -x "$(INSTALL_DIR)/disklens" ]; then \
		BIN="$(INSTALL_DIR)/disklens"; \
	elif [ -x "$(CURDIR)/$(BINARY)" ]; then \
		BIN="$(CURDIR)/$(BINARY)"; \
	else \
		BIN=""; \
	fi; \
	if [ -n "$$BIN" ]; then \
		echo "正在执行本机常见 Skill 路径只读漂移巡检..."; \
		drifted=0; \
		checked=0; \
		for p in $(SKILL_CHECK_PATHS); do \
			[ -f "$$p" ] || continue; \
			checked=$$((checked + 1)); \
			if "$$BIN" skill check "$$p" >/dev/null 2>&1; then \
				echo "  [一致] $$p"; \
			else \
				echo "  [漂移] $$p 与当前 CLI 内嵌版本不一致（仅只读提示，未自动覆盖）"; \
				drifted=1; \
			fi; \
		done; \
		if [ "$$checked" -eq 0 ]; then \
			echo "  （未发现常见路径下的 Skill 副本）"; \
		elif [ "$$drifted" -ne 0 ]; then \
			echo "提示: 可通过 SKILL_DIRS 或在 Makefile.local 中配置 SKILL_SYNC_CMD 同步上述漂移副本。"; \
		fi; \
	else \
		echo "提示: 尚未找到已构建的 disklens 二进制，已跳过 skill check 校验（可运行 make install-all）。"; \
	fi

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
