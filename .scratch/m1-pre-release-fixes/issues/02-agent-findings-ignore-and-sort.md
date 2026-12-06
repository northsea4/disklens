# 02: 为 MergeFindings 接入 Review Ignore、Bloat Watchdog 与排序

Status: ready-for-agent

## 背景

`internal/dossier/dossier.go:310-368` 的 `MergeFindings` 在合并新增 **Agent Finding** 生成 **Review Item** 时，未调用 `config.MatchIgnore`，也未在合并末尾按 `PhysBytes` 降序重排。导致用户对 Agent 识别目录（如 `~/dev/MAMP/db`）设置的 **Review Ignore** 与 **Bloat Watchdog** 失效，且 `status` Top 12 展示错位。

## 任务要求

1. 调整 `MergeFindings` 签名接收 `*config.Config`，对合并新增及覆写 `orphan` 的 **Review Item** 均执行 `MatchIgnore`，正确填充 `Ignored`、`IgnoreRule`、`IgnoreReason`、`WakeReason`。
2. 合并完成后统一按 `PhysBytes` 降序排序。
3. 在 `internal/dossier/dossier_test.go` 补充单测覆盖「Agent Finding 命中精确/Glob 忽略 + 触发膨胀唤醒 + 正确排序」。
