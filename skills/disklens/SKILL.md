---
name: disklens
description: Use when analyzing or freeing macOS disk space with disklens, inspecting large directories via scan/status/dossier, identifying unknown folders into findings.json, launching the review UI (serve --lan), or previewing/executing a saved Cleanup Plan (apply).
---

# disklens — Agent-Native macOS 磁盘透视与人机共审清理

你负责协助用户在 macOS 上安全、可追溯、可回滚地透视并释放磁盘空间。**本工具采用「AI 取证 + 人类审核 + 终端确认执行」三权分立模型：Web 看板与 AI 仅限只读分析及生成计划，严禁在未经用户明确书面授权下执行 `disklens apply --apply` 或任何删除操作。**

## 安全铁律

1. **AI 无擅自删权**：始终先执行只读分析与 `disklens apply`（默认 `--dry-run`）。仅当用户审阅过待清理条目、**明确书面要求现在执行**后，才能运行 `disklens apply --apply`（禁止在未获书面确认时传 `--apply` 或 `--yes`，禁止绕过 `disklens` 直接 `rm -rf`）。
2. **保护用户隐私**：调用 `disklens dossier` 默认加 `--redact`（脱敏用户名）；切勿把 `~/.ssh`、`~/.gnupg`、钥匙串、微信/QQ 聊天库、浏览器个人数据或无关私人文件内容上传至外部上下文。
3. **重下成本优先于大小**：区分 `zero`（本地编译产物/解压缓存）、`low`（npm/pip/Homebrew 下载包）、`high`（Android NDK/Playwright 内核/大模型权重）与 `irreplaceable`（数据库、聊天记录、iPhone MobileSync 备份、文档）。

## 前置检查：确认 CLI 已安装

开始第 1 步前，先确认本机 `PATH` 中已可执行 `disklens`：
```bash
command -v disklens && disklens --version
```
若未找到命令，暂停后续步骤并提示用户先任选其一安装：
- **Homebrew（推荐）**：`brew install northsea4/tap/disklens`
- **本地源码安装**：在 `disklens` 仓库根目录运行 `make install`（或开发期 `make link`），自动安装到 `~/.local/bin/disklens`（需确保 `~/.local/bin` 已加入 `PATH`）。

## 标准 5 步协作流程

### 第 1 步：采集只读快照并查看现状
```bash
disklens scan
disklens status
```
- **完成判据**：成功输出最新 **Snapshot** ID、SSD 占用与剩余空间、以及 Top 待审候选摘要。若提示 FDA（Full Disk Access）未完整授予，先提醒用户在系统设置中为终端开启「完全磁盘访问权限」后再继续，避免漏扫 `~/Library`。

### 第 2 步：导出脱敏取证包（Dossier）
```bash
disklens dossier --top 25 --min-mb 200 --redact -o /tmp/disklens-dossier.json
```
- **完成判据**：获得 `/tmp/disklens-dossier.json`，其中仅包含未被内置规则和既有 `findings.json` 覆盖的不明大户元数据（`path`、`phys_gb`、`delta_gb`、`files`、`mtime`、`localized_name`、`top_children`、`matched_apps_hint`、`suspected_orphan`）。

### 第 3 步：语义取证并回写 `findings.json`
逐条阅读 `suspects`，结合 `top_children`、`localized_name`、`matched_apps_hint` 与 `suspected_orphan` 推断目录归属与风险，生成 JSON 数组（如 `/tmp/disklens-findings.json`）并导入：
```bash
disklens import-findings /tmp/disklens-findings.json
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

### 第 4 步：启动人机共审 Web 看板
- 本机浏览器审核：`disklens serve`
- 手机局域网扫码审核（自动生成一次性 128-bit Token 与二维码）：`disklens serve --lan`
- 引导用户在看板中：
  1. 查看 **Physical Footprint**、**Growth Delta** 与 **Re-download Cost**；
  2. 为重要/不确定项挂载外置盘选择「冷备后清」（exFAT 盘会自动采用 BSD `.tar` 无损打包）；
  3. 留意 **Direct CLI Purge**（官方 CLI 直清）的「不进废纸篓」醒目警告；
  4. 对暂不清理但需持续监控的目录配置 **Review Ignore** 与 **Bloat Watchdog** 阈值（也可在终端用 `disklens ignore add`）；
  5. 点击「直接保存到电脑」写入 `plan.json`。
- **完成判据**：用户确认已在看板保存 `plan.json`（或已通过导出获取计划 JSON）。

### 第 5 步：终端只读预演与显式确认执行
1. 先运行只读预演，并向用户汇报逐项校验结果（红线检查、外置盘余量、`Direct CLI Purge` 提示、运行中进程警告）：
   ```bash
   disklens apply
   ```
2. **暂停等待用户明确书面确认**。仅当用户明确表示同意执行后，再在终端执行：
   ```bash
   disklens apply --apply
   ```
   （需要压缩归档时可附加 `--gzip`，需临时指定外置盘目录时可附加 `--backup-root /Volumes/<Disk>`）。
3. 执行后提示用户刷新 `disklens serve` 看板（「✅ 已处理」分页自动收录历史记录、`.tar` 冷备路径与 `restore.sh`），并建议执行一次 `disklens scan` 留存清理后快照对比释放效果。
- **完成判据**：`history.json` 记录本次执行条目、`plan.json` 已移除已完成项，且任何冷备条目均附带经 `tar -tf` 与 SHA-256 校验通过的归档及可执行 `restore.sh`。
