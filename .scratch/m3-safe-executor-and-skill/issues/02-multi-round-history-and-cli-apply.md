# 02: 实现 Execution History 多轮状态机与 disklens apply CLI

Status: resolved
Blocked by: 01

## 目标

打通 `disklens apply` 终端交互确认、多轮 **Execution History** 落盘以及执行后的状态同步。

## 任务要求

1. 在 `cmd/disklens/main.go` 接入 `disklens apply [plan.json]`（默认读取 `~/.local/share/disklens/plan.json`）：
   - 默认只读 `--dry-run`：逐项校验路径存在性、红线、运行中进程警告、外置盘余量与 **Direct CLI Purge** 醒目标注；
   - 传入 `--apply` 时在交互终端显示汇总并要求输入确认（支持 `--yes` 给已显式确认的自动化场景）；支持 `--gzip` 与 `--backup-root` 覆盖。
2. 执行完成后原子写入 `~/.local/share/disklens/history.json`（记录 `id`、`action`、`executed_at`、`archive_path`、`sha256`、`command`），并从 `plan.json` 中移除已完成项，确保下一轮审核从干净状态开始。
3. 与 M2 `internal/server` 对接：刷新网页即可自动将已执行项移入「✅ 已处理」分页并更新顶部实时磁盘空间。

## Comments

- 已在 `cmd/disklens/main.go` 接入 `disklens apply [plan.json]`（默认 `--dry-run`，支持 `--apply` 交互确认、`--yes`、`--gzip`、`--backup-root`），执行后原子追加 `history.json` 并从 `plan.json` 裁剪已完成项，与 M2 `internal/server` 「✅ 已处理」分页及实时磁盘状态联动通过测试。
