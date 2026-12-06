# 01: 实现 internal/executor 红线拦截、冷备归档校验与白名单直清

Status: resolved

## 目标

将经过实战验证的安全执行机制用 Go 原生实现为 `internal/executor`，不依赖外部 Python 或 `/usr/bin/trash`。

## 任务要求

1. **Redline 硬编码拦截**：
   - 拒绝删除 `/`、`/System`、`/Applications`、`/Library`、`/Users`、`/opt/homebrew`、`~`、`~/Library`、`~/Desktop`、`~/Documents`、`~/Downloads`、`~/Pictures`、`~/dev`、`~/.ssh`、`~/.gnupg`、`~/Library/Keychains`、`~/Library/Application Support/MobileSync`、`~/Library/Containers/com.tencent.qq`、`~/Library/Containers/com.tencent.xinWeChat`、`~/Library/Group Containers/HUAQ24HBR6.dev.orbstack` 等路径及其保护前缀。
2. **Cold Backup 原子流**：
   - 检查外置盘挂载与剩余空间（`est + 2 GiB <= free`）；
   - 调用 `tar -cf`（或 `--gzip` 时 `-czf`）打包，执行 `tar -tf`（或 `-tzf`）完整性验证并计算 SHA-256；
   - 每完成 1 项即增量更新 `manifest.json` 与可执行 `restore.sh`，确保中途断电也可恢复；
   - 仅校验通过后调用 `macos.TrashItem(src)`。
3. **Direct CLI Purge 白名单**：
   - 仅允许执行白名单内的官方维护命令（`docker builder prune -af && docker container prune -f`、`xcrun simctl delete unavailable`、`go clean -modcache`、`pnpm store prune`、`uv cache clean`、`brew cleanup -s`），执行前输出醒目「不进废纸篓」提示。
4. 编写 `internal/executor/executor_test.go`：验证红线拦截、命令注入拦截、tmp 目录内模拟冷备打包 + 校验 + `restore.sh` 真实还原闭环（不污染真实废纸篓）。

## Comments

- 已实现 `internal/executor`：硬编码 `Redline`（含子目录保护前缀与父级符号链接防逃逸检测）、外置盘余量（`+2 GiB`）预检 + BSD `tar`（`.tar` / `--gzip` `.tar.gz`）打包 + `tar -tf`/`-tzf` 校验 + SHA-256 + 增量 `manifest.json` 与可执行 `restore.sh` + 原生 `macos.TrashItem` 移入废纸篓、以及严格无 shell 的命令白名单与「不进废纸篓」提醒；`internal/executor/executor_test.go` 已覆盖红线/符号链接拦截、命令注入拦截、冷备还原闭环与 dry-run 只读保障。
