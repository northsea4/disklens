# 02: 搭建 React + Vite + Tailwind + shadcn/ui 多轮审核看板（含手机端适配）

Status: ready-for-agent
Blocked by: 01

## 目标

在 `web/` 下构建现代化、高信息密度的审核看板，编译至 `internal/server/dist/` 并通过 `make build` 打入单二进制。

## 任务要求

1. 初始化 `web/`（React + TypeScript + Vite + Tailwind CSS + shadcn/ui 组件：Button、Badge、Card、Input、Select、Tabs、Dialog、Switch、Toast）。
2. 顶部 KPI 区域：
   - 内置 SSD 当前占用与剩余空间进度条；
   - 预计本轮释放空间（拆分：废纸篓 / **Cold Backup** / **Direct CLI Purge**）；
   - 外置盘选择下拉框（自动读取挂载的 `/Volumes/*` 及 FS 类型，超余量标红预警，exFAT 提示 `.tar` 无损归档）；
   - 审核后预计剩余空间。
3. 主列表交互：
   - 展示每条 **Review Item** 的 **Physical Footprint**、**Growth Delta**、最后修改时间、**Re-download Cost** 徽标、运行中进程警告与 Finder 中文名；
   - 决策分段按钮：`保留` / `冷备后清` / `进废纸篓`（**Direct CLI Purge** 项为 `保留` / `纳入直清命令` 并强制显示橙红色「不进废纸篓」提醒；**Redline** 项锁定保留）；
   - 一键快捷操作：「选中零/低重下成本安全项」「全部重置」「直接保存到电脑 (`POST /api/plan`)」「导出 JSON」。
4. 移动端响应式适配（`<768px`）：切换为紧凑卡片排版、底部吸顶保存栏、大触控分段按钮。
