---
name: disklens
description: 当需要在 macOS 上使用 disklens 分析或释放磁盘空间、通过 scan/status/dossier 排查大体积目录、识别未知目录并写入 findings.json、启动 Web 审核看板（serve --lan），或预演与执行清理计划（apply）时使用。
---

# disklens — macOS 深度磁盘透视与人机共审清理

你负责协助用户在 macOS 上安全、可追溯、可回滚地透视并释放磁盘空间。**本工具采用「AI 取证 + 人类审核 + 终端确认执行」三权分立模型：Web 看板与 AI 仅限只读分析及生成计划，严禁在未经用户明确书面授权下执行 `disklens apply --apply` 或任何删除操作。**

## 安全铁律

1. **AI 无擅自删权**：始终先执行只读分析与 `disklens apply`（默认 `--dry-run`）。仅当用户审阅过待清理条目、**明确书面要求现在执行**后，才能运行 `disklens apply --apply`（禁止在未获书面确认时传 `--apply` 或 `--yes`，禁止绕过 `disklens` 直接 `rm -rf`）。
2. **保护用户隐私**：调用 `disklens dossier` 默认加 `--redact`（脱敏用户名）；切勿把 `~/.ssh`、`~/.gnupg`、钥匙串、微信/QQ 聊天库、浏览器个人数据或无关私人文件内容上传至外部上下文。
3. **重下成本优先于大小**：区分 `zero`（本地编译产物/解压缓存）、`low`（npm/pip/Homebrew 下载包）、`high`（Android NDK/Playwright 内核/大模型权重）与 `irreplaceable`（数据库、聊天记录、iPhone MobileSync 备份、文档）。

## 前置检查：确认 CLI 已安装与契约一致性

开始第 1 步前，先确认本机 `PATH` 中已可执行 `disklens`（`--version` 会一并输出内嵌的 `skill: <8位sha>` 指纹）：
```bash
command -v disklens && disklens --version
```
若未找到命令，暂停后续步骤并提示用户先任选其一安装：
- **Homebrew（推荐）**：`brew install --cask northsea4/tap/disklens`
- **本地源码安装**：在 `disklens` 仓库根目录运行 `make install`（或开发期 `make link`），自动安装到 `~/.local/bin/disklens`（需确保 `~/.local/bin` 已加入 `PATH`）。

确认命令可用后，紧接着执行 **CLI ↔ Skill 契约一致性自检**：
```bash
disklens skill check <当前 SKILL.md 路径>
```
- **退出码 `0`**：当前 `SKILL.md` 与本机 `disklens` 二进制内嵌版本完全匹配，方可继续第 1 步。
- **退出码非 `0`**：表示存在 **CLI / Skill 版本漂移**（可能是 CLI 已升级但 Skill 滞后，或 Skill 超前而本机 CLI 为旧版）。**必须先停止后续操作并提醒用户存在版本漂移**，严禁带着与当前 CLI 不匹配的 Skill 盲跑后续命令。处理路径二选一：
  1. 运行 `disklens skill print` 原样读取当前实际运行 CLI 内嵌的精确 `SKILL.md` 契约，并按其内容执行；
  2. 提示用户按对应安装方式同步更新 CLI 或 Skill（如 `brew upgrade`、仓库 `make install`、`skills-manager-cli` 或 `npx skills update`）后重新运行 `disklens skill check` 核验通过再继续。

## 标准 5 步协作流程

### 第 1 步：采集只读快照并查看现状
```bash
disklens scan
disklens status [--snapshot <id>]
```
- **默认扫描范围与红线**：全盘 `disklens scan` 默认扫描 8 个 macOS 标准根（`/Applications`、`/Library`、`/opt`、`/private/var`、`/private/tmp`、`/Users/Shared`、`~`、`~/Library`）以及 `config.yaml` 中配置的 `scan_include` 额外扫描路径（可用 `disklens ignore list` 查看，亦可在 Web 看板管理）。`/private/tmp` 等系统根目录本身受红线保护，禁止整根清理，仅可针对其内部具体无害子项评估。
- **定向扫描（纳入独立扫描历史）**：若只需聚焦排查某个或若干特定目录，使用：
  ```bash
  disklens scan --path <dir> [--path <dir2>] [--top 20] [--json] [-o /tmp/report.json] [--no-save]
  ```
  定向模式默认采用更细粒度阈值（目录 `1 MiB` / 单文件 `10 MiB`），且**默认保存为独立配额的定向快照**（`scope: "targeted"`，不挤占全盘 20 份历史配额，也不污染全盘增长趋势与全盘 Delta；同目标多次定向扫描自动互相计算增长差值）。输出（及 `--json` 中的 `snapshot_id`）会给出本次定向快照 ID，可直接衔接后续 `dossier` 与 Web 看板审核；仅在做纯一次性脚本查询、不希望入历史时才传 `--no-save`。
- **完成判据**：成功输出本次 **Snapshot** ID（全盘或定向）、占用统计与待审摘要。若全盘扫描提示 FDA（Full Disk Access）未完整授予，先提醒用户在系统设置中为终端开启「完全磁盘访问权限」后再继续，避免漏扫 `~/Library`。

### 第 2 步：导出脱敏取证包（Dossier）
```bash
# 默认面向最新快照（支持全盘或定向），也可用 --snapshot <id> 精准指定
disklens dossier [--snapshot <id>] --top 25 --redact -o /tmp/disklens-dossier.json
```
- 全盘快照默认 `--min-mb 200`；定向快照未显式传 `--min-mb` 时自动降至 `10` MiB，并直接以定向目标目录作为有效父根提取其下未覆盖大目录与直属超大单文件。
- **完成判据**：获得 `/tmp/disklens-dossier.json`，其中仅包含未被内置规则和既有 `findings.json` 覆盖的不明大目录及直属超大单文件（目录默认为 `entry_type: "dir"`，直属超大单文件标记为 `entry_type: "file"`），包含 `path`、`entry_type`、`phys_gb`、`delta_gb`、`files`、`mtime`、`localized_name`、`top_children`、`matched_apps_hint`、`suspected_orphan` 等脱敏元数据。

### 第 3 步：语义取证并回写 `findings.json`
逐条阅读 `suspects`（包含大目录与 `entry_type: "file"` 的直属超大单文件），结合 `top_children`、`localized_name`、`matched_apps_hint` 与 `suspected_orphan` 推断归属与风险，生成 JSON 数组（如 `/tmp/disklens-findings.json`，`path` 可为目录路径或单文件路径）并导入：
```bash
disklens import-findings /tmp/disklens-findings.json
```
- **语义取证与去噪纪律**：
  - `dossier` 已默认排除正常已安装的 `/Applications/*.app` 本体；**严禁** AI 把正常在用的已安装应用本体、常规核心工具链写入 `findings.json` 作为 `review + keep` 噪音卡片。
  - 若某条目仅需标记为「已核查覆盖」以防止 `dossier` 重复吐出，而不在看板生成干扰卡片，可在 `Finding` 中使用可选字段 `"suppress_review": true`。
- **维护命令**：
  ```bash
  # 查看 findings.json 总数、更新时间、keep/suppress_review 数量及明细
  disklens findings list [--json]

  # 移除指定路径或批量清理历史 /Applications/*.app、~/Applications/*.app 噪音项
  disklens findings remove <path...>
  disklens findings remove --prune-apps

  # 校验合法并自动备份原文件后，整份替换现有 findings.json
  disklens import-findings --replace /tmp/disklens-findings.json
  ```
每条 `Finding` 必须包含以下字段：
```json
[
  {
    "path": "~/dev/example-db/data",
    "title": "本地开发数据库数据目录",
    "owner_app": "MySQL",
    "category": "本地开发数据库",
    "risk": "backup",
    "re_download_cost": "irreplaceable",
    "action_mode": "backup_recommended",
    "recommended_action": "keep",
    "explain": "包含本地建库数据文件（ibdata1/binlog），不可重建，如不再使用请先冷备到外置盘再清理。"
  }
]
```
字段枚举约束：
- `risk`: `safe` | `review` | `backup` | `redline`
- `re_download_cost`: `zero` | `low` | `high` | `irreplaceable`
- `action_mode`: `trash` | `backup_recommended` | `redline`
- `recommended_action`: `keep` | `trash` | `backup_then_trash`
- 任何疑似系统核心、密钥、本地数据库、用户创作或 iOS 备份目录，务必标为 `backup` 或 `redline`，**宁可保守保留或建议冷备，绝不误标 `safe`**。
- **完成判据**：`disklens import-findings` 返回成功且 `disklens status` 展示出已合并的语义结论。

### 第 4 步：开看板前状态预检与启动人机共审 Web 看板
无论本轮执行的是**全盘扫描**还是**定向扫描**，只要分析产生了待用户决策的候选条目，均应按当前对话实际上下文，**主动引导或启动对应快照的 Web 审核看板**（切勿因使用 `scan --path` 而跳过看板只给纯终端路径；即使只做了只读分析，也应在汇报末尾明确告知可打开该快照对应的看板进行可视化勾选）。

启动或复用 `disklens serve` 前，**强制先做以下 3 项检查并向用户说明**：
1. **检查取证完整性**：运行 `disklens status [--snapshot <id>]` 确认本轮目标快照是否已完成取证（是否存在大量未覆盖 `dossier` 缺口；定向扫描中未覆盖项虽也会自动以「定向发现」待审卡片呈现，但对复杂目录仍建议先完成 `dossier` + `import-findings` 再交由人类审核）。
2. **检查 `findings.json` 质量**：结合 `disklens status` 或 `disklens findings list` 检查 `findings.json` 更新时间与 `keep` 噪音占比。
3. **检查服务版本一致性**：若已有 `disklens serve` 进程在运行，通过 `/api/status` 返回的 `version`（及 `skill_sha`）字段对照 `disklens --version`；若版本落后或指纹不一致，须先停旧进程并**立即用新版重启**后再提供访问地址。

启动与视角选择：
- **按当前上下文聚焦指定快照（Agent 推荐）**：
  - 本机浏览器审核：`disklens serve --snapshot <id>`（若同版本看板已在运行，可直接提供带 `?snapshot=<id>` 的访问链接，无需重启）
  - 手机局域网扫码审核（自动生成一次性 128-bit Token 与二维码，且链接自动附带 `snapshot=<id>`）：`disklens serve --lan --snapshot <id>`
- **无特定指定时默认展示最新快照**：`disklens serve` / `disklens serve --lan` 默认加载最新一次扫描（不限全盘或定向），看板顶部支持随时在全盘与各次定向扫描历史之间切换，且「增长趋势」页始终只统计全盘快照。
- 引导用户在看板中：
  1. 确认顶部当前处于预期的扫描记录（全盘或本次定向扫描目标），并按需通过扫描历史切换器对照其他快照；
  2. 查看 **物理占用（Physical Footprint）**、**增长差值（Growth Delta）** 与 **重下成本（Re-download Cost）**；
  3. 为重要/不确定项挂载外置盘选择「冷备后清」（exFAT 盘会自动采用 BSD `.tar` 无损打包）；
  4. 留意 **官方 CLI 直清（Direct CLI Purge）** 的「不进废纸篓」醒目警告；
  5. 对暂不清理但需持续监控的目录配置 **审核忽略（Review Ignore）** 与 **膨胀唤醒（Bloat Watchdog）** 阈值（也可在终端用 `disklens ignore add`）；
  6. 点击「保存清理计划」写入 `plan.json`（多快照视图之间切换保存不会静默清空其他视图已有计划项）。
- **完成判据**：用户确认已在看板保存 `plan.json`（或已通过导出获取计划 JSON）。

### 第 5 步：生成/预演计划与显式确认执行
1. **规范生成单点计划（替代手写 `plan.json`）**：若需在终端直接把特定目标加入清理计划，使用 `plan add`（纯写入 `plan.json`、自动走红线校验并保留既有计划项）：
   ```bash
   disklens plan add <path...> [--action trash|backup_then_trash] [--title "..."]
   ```
2. **只读预演与展示精确路径清单**：运行只读预演，并向用户汇报逐项校验结果（红线检查、外置盘余量、官方 CLI 直清提示、运行中进程警告）：
   ```bash
   disklens apply
   ```
   > **安全铁律细则**：即使在用户口头提出删除特定目标后，通过 `plan add` 生成计划（尤其是自动扩展了关联目录如 `system-images`/`.ini`）后，仍须先执行 `disklens apply` 并**暂停向用户展示预演精确路径清单**，获用户书面确认后再执行 `disklens apply --apply`（严禁跳步直接连跑 `--apply --yes`）。
3. **显式确认后执行**：仅当用户明确表示同意执行后，再在终端执行：
   ```bash
   disklens apply --apply
   ```
   （需要压缩归档时可附加 `--gzip`，需临时指定外置盘目录时可附加 `--backup-root /Volumes/<Disk>`）。
4. 执行后提示用户刷新 `disklens serve` 看板（「✅ 已处理」分页自动收录历史记录、`.tar` 冷备路径与 `restore.sh`），并建议执行一次 `disklens scan` 留存清理后快照对比释放效果。
- **完成判据**：`history.json` 记录本次执行条目、`plan.json` 已移除已完成项，且任何冷备条目均附带经 `tar -tf` 与 SHA-256 校验通过的归档及可执行 `restore.sh`。
