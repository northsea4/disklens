# disklens

开源、Agent-Native、人机共审、支持外置盘无损冷备与多轮渐进清理的 macOS 深度磁盘治理工具。

- **看清再动**：Go + CGO 调用 macOS 原生 `getattrlistbulk()` 多线程扫描（几十秒扫完数百万文件），APFS 物理块统计（`ATTR_FILE_ALLOCSIZE`）+ 硬链接 inode 去重 + `fstat(st_dev)` 严防跨挂载。
- **70% 避坑规则 + 30% Agent 语义取证**：内置重下成本分层（`zero`/`low`/`high`/`irreplaceable`）与 `preserve` 保护白名单（自动保住 `~/.gradle/gradle.properties`、`modules-2`、JetBrains 插件包等）；未命中规则的不明大户可导出脱敏 `dossier` 交由任意 AI Agent 验明正身并持久化至 `findings.json`。
- **排除不失明 & 多快照趋势**：支持 `Review Ignore`（精确 / Glob / 规则 ID）与 `Bloat Watchdog` 膨胀唤醒阈值，以及独立的 `Scan Exclude` 扫描跳过列表；每次扫描存为 `.json.gz` 历史快照并自动计算 `Growth Delta`。
- **嵌入式 Web 审核看板 & 局域网手机扫码**：React + Vite + Tailwind CSS + shadcn/ui 看板通过 `//go:embed` 打入单二进制，支持 `--lan` 一次性随机 Token + 终端二维码手机审批；Web 端与 AI 严禁直接删文件。
- **事务级安全执行**：默认 `--dry-run`；硬编码 `Redline` 红线路径 + 符号链接不穿透拦截；冷备自动按外置盘 FS 适配（exFAT 强制 BSD `tar` 无损归档 + `tar -tf` 完整性校验 + SHA-256 + `manifest.json` + 一键 `restore.sh`）；标准移除统一调用 Objective-C Foundation `NSFileManager.trashItemAtURL`（支持 Finder「放回原处」）；官方 CLI 直清严格白名单校验并强制提示「不进废纸篓」。

## 安装与构建

### Homebrew（macOS 推荐）

```bash
brew install northsea4/tap/disklens
```

（Homebrew 发布为可选项：推送 `v*` tag 触发 Release 时，未配置 `HOMEBREW_TAP_GITHUB_TOKEN` Secret 会仅发布 GitHub Release 并自动跳过 Homebrew Tap 推送；如需启用，需准备 `northsea4/homebrew-tap` 仓库并配置该 Secret，详见 `.github/workflows/release.yml` 与 `.goreleaser.yaml`。）

### 源码构建与本机安装

依赖：Go 1.24+（需开启 CGO 与 Xcode Command Line Tools）、Node.js 20+、`pnpm` 10+。

```bash
git clone https://github.com/northsea4/disklens.git
cd disklens

# 构建单二进制至 ./bin/disklens（自动构建 web/ 前端并嵌入）
make build

# 安装稳定副本到 ~/.local/bin/disklens（可通过 INSTALL_DIR=/usr/local/bin 覆盖）
make install

# 或开发期软链到 ~/.local/bin/disklens（后续 make build / make build-go 自动生效）
make link

# 卸载
make uninstall
```

## 5 步标准使用流程

```bash
# 1. 只读扫描并保存压缩快照
./bin/disklens scan
./bin/disklens status

# 2. 导出脱敏取证包交由 AI Agent 分析并回写语义结论
./bin/disklens dossier --top 25 --min-mb 200 --redact -o /tmp/dossier.json
./bin/disklens import-findings /tmp/findings.json

# 3. 管理审核忽略与膨胀唤醒（仍统计真实体积）
./bin/disklens ignore add "~/dev/example-db/data" --reason "本地业务库" --warn-above-gb 30 --warn-growth-gb 5
./bin/disklens ignore list

# 4. 启动 Web 审核看板（--lan 支持局域网手机扫码，仅保存 plan.json）
./bin/disklens serve --lan

# 5. 终端预演与确认执行 Cleanup Plan
./bin/disklens apply            # 默认 --dry-run，只读逐项校验
./bin/disklens apply --apply    # 交互式确认后执行冷备 / 废纸篓 / 白名单直清
```

## Agent Skill 集成

仓库内置标准 Agent 技能描述：[skills/disklens/SKILL.md](skills/disklens/SKILL.md)，可直接链接或复制到 Claude Code / Codex / Antigravity / Cursor 的技能目录中使用：

```bash
mkdir -p ~/.agents/skills
ln -s "$(pwd)/skills/disklens" ~/.agents/skills/disklens
```

## 测试与架构文档

```bash
CGO_ENABLED=1 go vet ./...
CGO_ENABLED=1 go test -race ./...
```

- 领域术语表：[GLOSSARY.md](GLOSSARY.md)
- 总体架构：[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- 架构决策记录：[docs/adr/](docs/adr/)
- 里程碑需求与工单：[`.scratch/`](.scratch/)（详见 [docs/agents/issue-tracker.md](docs/agents/issue-tracker.md)）
