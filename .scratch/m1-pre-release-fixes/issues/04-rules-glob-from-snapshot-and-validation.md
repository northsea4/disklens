# 04: 规则通配匹配改读 Snapshot 与 Ignore Type 校验

Status: resolved

## 背景

1. `internal/rules/engine.go:263` 的 `resolveRulePaths` 使用 `filepath.Glob` 实时查询宿主机磁盘而非 `snap.Scan.Dirs`，导致历史 **Snapshot** 离线回放失真且难以单测。
2. `internal/config/config.go:105` 的 `AddIgnore` 未校验非法 `Type`（如误传 `--type regex` 会被静默当作 `exact`）。
3. `internal/scanner/scanner.go:208` 静默吞掉了非 `os.ErrNotExist` 的 `ScanPath` 失败。

## 任务要求

1. `resolveRulePaths` 改为直接基于 `dirMap`（和 `fileMap`）执行通配匹配，摆脱对实时文件系统的耦合。
2. `config.AddIgnore` 改为返回 `error`，显式校验 `Type` 仅接受 `""` / `exact` / `glob` / `rule_id`。
3. `ScanMacOS` 对非 `ErrNotExist` 的扫描失败向 `OnProgress` 输出告警并累计错误数。

## Comments

- `resolveRulePaths` 已改为基于快照 `dirMap` 与 `fileMap` 执行通配与保留匹配，脱离实时磁盘依赖；`config.AddIgnore` 改为返回 `error` 并校验 `Type`（仅允许 `""`/`exact`/`glob`/`rule_id`）及非空匹配项；`ScanMacOS` 通过 `scanTargetList` 对非 `os.ErrNotExist` 失败输出告警并累计 `Errors`。单测均已覆盖。
