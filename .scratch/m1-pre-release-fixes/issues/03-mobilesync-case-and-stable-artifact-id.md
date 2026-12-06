# 03: 修复 MobileSync 大小写误判与构建产物 ID 跨轮稳定性

Status: resolved

## 背景

1. `internal/rules/engine.go:398` 将已转小写的 `fl` 与 `"mobileSync"`（含大写 `S`）比较，恒为 `false`，导致 iPhone 本地备份目录 `~/Library/Application Support/MobileSync` 被误判为疑似卸载残留。
2. `internal/rules/engine.go:359` 的构建产物 ID 为 `artifact-<idx>-<name>`，依赖当前轮次体积排名 `idx`，一旦两轮 **Snapshot** 间体积排名变动，ID 会漂移，直接破坏 M2/M3 的 **Execution History** 与 **Cleanup Plan** 关联。

## 任务要求

1. 将 `engine.go:398` 修正为 `"mobilesync"`，并在内置规则中将 `~/Library/Application Support/MobileSync` 列为 **Redline**（iPhone/iPad 本地备份，请在 Finder/设备管理中清理）。
2. 将构建产物 **Review Item** 的 `ID` 改为仅基于规范化相对路径的确定性哈希/标识（如 `artifact-<sha256前8位>-<proj>-<bn>`），彻底移除排名序号 `idx`。
3. 补充单测验证 `MobileSync` 不会被标为卸载残留，且同一路径在排名变化前后生成完全一致的 `ID`。

## Comments

- 已将 `engine.go` 大小写比较修正为 `"mobilesync"`，在 `internal/rules/builtin/ide_browser.yaml` 增加 `redline-mobilesync` 红线规则，并将项目构建产物 ID 改为 `artifact-<sha256前8位>-<proj>-<bn>`；单测验证跨轮排名变化 ID 不漂移且 `MobileSync` 不被误判为残留。
