# 03: 实现「已忽略 + 膨胀唤醒」「增长排行」与「已处理」多轮视图

Status: resolved
Blocked by: 02

## 目标

完整落地 `ADR-0003` 的多快照趋势与可审计排除体验。

## 任务要求

1. **「🙈 已忽略」分页**：
   - 任意待审卡片提供「忽略此项」弹窗，支持选择 `exact` / `glob` / `rule_id`、填写原因备注、可选设置 **Bloat Watchdog**（`warn_above_gb` / `warn_growth_gb`）；
   - 在「已忽略」分页按真实 **Physical Footprint** 排序展示全部被忽略项，支持一键取消忽略或调整阈值；
   - 触发 **Bloat Watchdog** 的条目自动浮回「全部待审」顶部并高亮显示唤醒原因。
2. **「📈 增长排行」视图与历史趋势**：
   - 基于多份 **Snapshot** 展示磁盘剩余空间历史变化条/折线；
   - 支持一键按 **Growth Delta** 从高到低筛选出近期暴涨目录。
3. **「✅ 已处理」分页**：
   - 读取 **Execution History** 与磁盘存在性状态，展示处理时间、动作类型与外置盘 `.tar` 归档路径。

## Comments

- 已完整实现「🙈 已忽略 + Bloat Watchdog 膨胀唤醒 + Scan Exclude 管理」「📈 增长排行 + 多快照空间趋势」「✅ 已处理（Execution History + 磁盘存在性检测 + 冷备 `.tar`/SHA-256 归档展示）」三大视图。
