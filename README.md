# disklens

面向 macOS 的开源深度磁盘透视与人机共审安全清理工具。

采用 **「AI 取证 + 人类审核 + 终端确认执行」** 三权分立模型：Web 看板与 AI 只做只读分析与计划编制，真正的文件冷备或清理只在终端由你显式确认后执行。

## 核心特性

- **高速精准扫描**：基于 macOS 原生 `getattrlistbulk()` 多线程扫描，按 APFS 真实物理块占用统计，自动去重硬链接并严防跨挂载误扫；全盘模式默认扫描 8 个标准根（`/Applications`、`/Library`、`/opt`、`/private/var`、`/private/tmp`、`/Users/Shared`、`~`、`~/Library`），并支持 `scan_include` 自定义额外扫描路径与 `--path` 即时定向扫描。
- **内置规则 + AI 语义取证**：内置重下成本分层（`zero` / `low` / `high` / `irreplaceable`）与保护白名单（`dossier` 默认排除正常已安装的 `/Applications/*.app` 本体）；未命中的大体积目录及直属超大单文件（`entry_type: "file"`）均可导出脱敏取证包（`dossier`），交由任意 AI Agent 分析并回写结论（支持 `suppress_review` 去噪与 `findings` 维护）。
- **排除不失明 & 多快照趋势追踪**：`Review Ignore` 隐藏已审目录但继续统计真实体积，支持膨胀唤醒阈值（Bloat Watchdog）；全盘扫描与 `--path` 定向扫描分别按独立配额保存压缩快照历史（互不挤占），全盘趋势仅基于全盘快照计算，同目标定向扫描也自动对比增长差值（Growth Delta）。
- **内置 Web 审核看板 & 手机扫码**：单二进制内嵌 Web 界面，支持在**全盘快照与定向扫描历史之间自由切换**（支持 `--snapshot <id>` / `?snapshot=<id>` 直达指定扫描），支持 `--lan` 生成一次性随机令牌与终端二维码手机审批；看板可管理审核忽略与自定义额外扫描路径（`scan_include`），且仅生成清理计划，无任何删除接口。
- **事务级安全执行**：默认 `--dry-run` 只读预演；内置红线路径（含 `/System`、`/usr`、`/private/tmp` 根目录本身及 `~/.ssh` 等敏感路径）与防符号链接穿透拦截；支持外置盘无损冷备（exFAT 自动 BSD `tar` 归档 + SHA-256 校验 + 一键 `restore.sh`）、标准废纸篓移除（支持 Finder「放回原处」）及官方 CLI 白名单直清。

## 安装

### Homebrew（推荐）

```bash
brew install --cask northsea4/tap/disklens
```

### GitHub Releases 预编译包

从 [Releases](https://github.com/northsea4/disklens/releases) 下载对应架构压缩包（Apple Silicon 选 `darwin_arm64`，Intel 选 `darwin_amd64`），解压后将 `disklens` 放入 `PATH`（例如 `/usr/local/bin` 或 `~/.local/bin`）。

安装后可验证版本：

```bash
disklens --version
```

> **权限提示**：如需完整扫描 `~/Library` 等受保护目录，建议在「系统设置 → 隐私与安全性 → 完全磁盘访问权限」中为当前终端授权。

## 快速开始（5 步标准流程）

### 1. 只读扫描并查看现状

```bash
# 全盘扫描（默认覆盖 8 个标准根 + config.yaml 中的 scan_include）并保存压缩历史快照
disklens scan
# 查看最新快照概览（或通过 --snapshot <id> 查看指定全盘/定向快照）、findings.json 摘要与未覆盖 dossier 缺口提示
disklens status [--snapshot <id>]

# 定向扫描指定目录（可重复传 --path；默认保存为独立配额的定向快照，可直接接入 dossier 与 Web 看板；纯一次性查询可加 --no-save）
disklens scan --path /private/tmp --path ~/Downloads --top 20
disklens scan --path ~/Downloads --json
disklens scan --path ~/Downloads -o /tmp/downloads-scan.json --no-save
```

> **说明**：全盘扫描默认覆盖 `/Applications`、`/Library`、`/opt`、`/private/var`、`/private/tmp`、`/Users/Shared`、`~`（不含 `Library`）与 `~/Library` 共 8 个根（`/private/tmp` 等系统根目录本身受红线保护，仅允许清理其内部具体无害条目）；如需持续纳入其他目录，可在 `~/.config/disklens/config.yaml` 中配置 `scan_include`，或在 Web 看板设置中添加，并通过 `disklens ignore list` 查看。定向扫描（`--path`）默认采用更细粒度阈值（`1 MiB` 目录 / `10 MiB` 单文件），并默认保存为独立的定向快照（不挤占全盘 20 份历史配额，也不污染全盘增长趋势；需要跳过落盘时传 `--no-save`）。

### 2. 导出脱敏取证包并回写 AI 结论（可选）

将未被内置规则覆盖的不明大目录及直属超大单文件（`entry_type: "file"`）脱敏导出，交由 AI Agent 识别后导入结论：

```bash
# 默认面向最新快照（全盘或定向），也可指定 --snapshot <id>（定向快照未指定 --min-mb 时默认 10 MiB）
disklens dossier [--snapshot <id>] --top 25 --redact -o /tmp/dossier.json
disklens import-findings /tmp/findings.json

# 校验并备份原文件后整份替换 findings.json，或维护已有条目
disklens import-findings --replace /tmp/findings.json
disklens findings list [--json]
disklens findings remove --prune-apps
```

### 3. 管理审核忽略与膨胀唤醒（可选）

暂不清理但仍需持续跟踪体积的目录，可加入审核忽略并设置唤醒阈值：

```bash
disklens ignore add "~/dev/example-db/data" --reason "本地业务库" --warn-above-gb 30 --warn-growth-gb 5
disklens ignore list
```

### 4. 启动 Web 审核看板并保存清理计划

```bash
# 本机浏览器审核（默认展示最新一次扫描，顶部可自由切换全盘与各次定向快照）
disklens serve

# 或直接聚焦指定快照（全盘或定向均可）
disklens serve --snapshot <id>

# 或局域网手机扫码审核（生成一次性随机令牌与二维码）
disklens serve --lan [--snapshot <id>]
```

在看板中勾选处理策略（废纸篓 / 外置盘冷备后清 / 保留）并点击「保存清理计划」，生成清理计划 `plan.json`。

### 5. 终端预演与确认执行

除了在 Web 看板保存计划，也可在终端通过 `disklens plan add` 规范生成单点清理计划（自动走红线校验并保留既有计划项）：

```bash
# 将指定目标写入 plan.json（纯写计划，不删文件）
disklens plan add ~/Library/Caches/example-cache --action trash --title "清理示例缓存"

# 只读预演（默认 --dry-run，逐项校验红线、外置盘余量、运行中进程与精确路径清单）
disklens apply

# 确认无误后正式执行
disklens apply --apply
```

## 常用命令速查

| 命令 | 说明 |
| :--- | :--- |
| `disklens scan` | 全盘只读扫描（8 个默认根 + `scan_include`）并保存压缩历史快照 |
| `disklens scan --path <dir> [--top 20] [--json] [-o <file>] [--no-save]` | 定向扫描指定目录（可重复 `--path`），默认保存为独立配额的定向快照并输出 `snapshot_id`（`--no-save` 跳过落盘） |
| `disklens status [--snapshot <id>]` | 查看最新或指定快照（全盘/定向）概览、空间变化、历史快照计数、`findings.json` 摘要与 `dossier` 缺口提示 |
| `disklens dossier [--snapshot <id>]` | 导出最新或指定快照中未覆盖大目录及直属超大单文件的脱敏取证包供 AI Agent 分析（默认排除正常已安装 `.app`） |
| `disklens import-findings [--replace] <file>` | 导入 AI Agent 生成的语义取证结论（支持目录与单文件路径；`--replace` 校验并备份后整份替换） |
| `disklens findings <list\|remove>` | 查看 `findings.json` 统计/明细（`list [--json]`），或移除指定路径及历史 `.app` 噪音项（`remove <path...> [--prune-apps]`） |
| `disklens ignore <add\|list\|rm>` | 管理审核忽略规则、膨胀唤醒阈值，并可通过 `list` 查看 `scan_exclude` 与 `scan_include` |
| `disklens serve [--lan] [--port 8765] [--snapshot <id>]` | 启动内置 Web 审核看板（支持全盘/定向快照历史切换、`?snapshot=<id>` 直达、管理忽略与 `scan_include`，`/api/status` 暴露 `version` 与 `skill_sha`） |
| `disklens plan add <path...> [--action trash\|backup_then_trash] [--title <title>]` | 校验红线并将指定目标规范写入/合并至 `plan.json`（替代手写计划） |
| `disklens apply [plan.json] [--apply]` | 预演校验或安全执行已保存的清理计划 |
| `disklens skill check <path> [--json]` | 校验指定 `SKILL.md` 与当前 CLI 内嵌版本的 SHA-256 一致性，防止 CLI/Skill 版本漂移 |
| `disklens skill print` | 向 stdout 原样输出当前 CLI 二进制内嵌的完整 `SKILL.md` |

运行 `disklens --help` 或 `disklens <命令> --help` 查看完整参数。

## 配合 AI Agent 使用（Agent Skill）

如果你使用 **Claude Code、Codex、Cursor、Antigravity** 等 AI 工具，可以安装内置的 [disklens Skill](skills/disklens/SKILL.md)，让 AI 直接按安全规范协助你扫描磁盘、识别未知大目录并生成清理计划。

> **前提**：请先完成上方的 `disklens` CLI 安装（`disklens --version` 可正常运行）。
>
> **版本一致性自检**：`disklens --version` 会展示内嵌的 `skill:` 8 位指纹；可随时运行 `disklens skill check <SKILL.md 路径>` 校验本地 Skill 是否与当前运行的 CLI 一致，或通过 `disklens skill print` 直接查看/导出当前 CLI 的精确配套 Skill。

### 安装 Skill

#### 方式一：使用 `npx skills` 一键安装（推荐）

无需克隆仓库，直接运行并按提示选择你使用的 AI 工具即可全局安装：

```bash
npx skills add northsea4/disklens --skill disklens -g
```

后续可通过 `npx skills update` 更新。

#### 方式二：无 Node.js 环境直接下载

```bash
mkdir -p ~/.agents/skills/disklens
curl -fsSL https://raw.githubusercontent.com/northsea4/disklens/main/skills/disklens/SKILL.md \
  -o ~/.agents/skills/disklens/SKILL.md
```

如果你的 AI 工具使用独立技能目录，可将 `SKILL.md` 复制到对应路径（如 `~/.claude/skills/disklens/SKILL.md`、`~/.codex/skills/disklens/SKILL.md` 或 `~/.cursor/skills/disklens/SKILL.md`）。

### 使用方式与提示词示例

安装完成后，在 AI 工具中直接用自然语言发起对话即可。Agent 会自动遵循 **只读分析 → 导出脱敏取证包 → 人工审核 → 预演确认** 流程，未经你明确书面同意不会执行删除。

可直接复制以下提示词使用：

- **首次完整磁盘体检 + Web 看板审核（最常用）**
  ```text
  用 disklens 帮我做一次完整的 macOS 磁盘体检：先扫描并汇总占用最高的目录，对未识别的大目录导出脱敏 dossier 分析并导入 findings，然后启动 Web 审核看板让我勾选清理计划，不要擅自执行删除。
  ```
  > 如需用手机扫码审核，可在句末补一句「开启 `--lan` 局域网手机扫码」。

- **排查最近磁盘突然变满的原因**
  ```text
  我 Mac 最近可用空间掉得很快，用 disklens 扫一下并结合历史快照对比哪些目录增长最多，按重下成本帮我分出“可放心清的缓存”和“必须保留或先冷备的数据”。
  ```

- **逐个识别看不懂的大目录**
  ```text
  用 disklens 导出超过 200MB 的未知目录脱敏取证包，逐条告诉我它们属于什么应用、清理后有什么影响，分析完把结论导入 findings。
  ```

- **暂不清理但开启膨胀监控**
  ```text
  用 disklens 把 ~/dev/example-db/data 加入审核忽略，备注“本地业务库”，并设置体积超过 30GB 或单次增长超过 5GB 时重新提醒我。
  ```

- **在看板勾选完毕后，做终端安全预演**
  ```text
  我已经在 Web 审核看板保存好清理计划了，先用 disklens 做一次 dry-run 预演，把每项的清理方式、外置盘冷备空间和风险提示列给我看；在我明确回复“确认执行”前不要加 --apply。
  ```

## 源码构建与开发

依赖：Go 1.26.1+（需开启 CGO 与 Xcode Command Line Tools）、Node.js 20+、`pnpm` 10+。

```bash
git clone https://github.com/northsea4/disklens.git
cd disklens

# 查看全部可用 Make 命令
make

# 构建前端并编译单二进制至 ./bin/disklens
make build

# 安装到 ~/.local/bin/disklens（可通过 INSTALL_DIR=/usr/local/bin 覆盖）
make install

# 一键安装 CLI + 同步本地 Skill + 常见路径只读漂移巡检
make install-all

# 仅同步本地 Skill（支持指定多个目录或软链模式）
make install-skill SKILL_DIRS="$HOME/.agents/skills/disklens $HOME/.claude/skills/disklens"
make install-skill SKILL_MODE=link

# 或开发期软链到 ~/.local/bin/disklens（后续重新构建自动生效）
make link

# 运行测试与静态检查
make test
CGO_ENABLED=1 go vet ./...
CGO_ENABLED=1 go test -race ./...

# 卸载
make uninstall
```

> **按个人习惯定制本地同步（`Makefile.local`）**：仓库已忽略 `Makefile.local` 且主 `Makefile` 会自动加载它。你可以新建 `Makefile.local` 持久化本机的 `INSTALL_DIR`、`SKILL_DIRS`、`SKILL_MODE` 或自定义同步命令 `SKILL_SYNC_CMD`（设置后 `make install-skill` / `make install-all` 将改为执行该命令），例如：
>
> ```makefile
> # 示例 1：同步到多个 Agent 目录
> SKILL_DIRS = $(HOME)/.agents/skills/disklens $(HOME)/.claude/skills/disklens
>
> # 示例 2：使用自定义 Skill 管理器（如 skills-manager-cli）
> # SKILL_SYNC_CMD = $(HOME)/.skills-manager/bin/skills-manager-cli skills update disklens
> ```

## 相关文档

- 领域术语表：[GLOSSARY.md](GLOSSARY.md)
- 总体架构：[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- 架构决策记录：[docs/adr/](docs/adr/)
- 里程碑与工单：[`.scratch/`](.scratch/)（详见 [docs/agents/issue-tracker.md](docs/agents/issue-tracker.md)）
- 发版与 Homebrew Tap 配置：[`.goreleaser.yaml`](.goreleaser.yaml)（推送 `v*` tag 时若已配置 `HOMEBREW_TAP_GITHUB_TOKEN` 将自动同步至 `northsea4/homebrew-tap`，未配置时仅发布 GitHub Release）

## 许可证

本项目基于 [GNU AGPLv3](LICENSE) 开源。
