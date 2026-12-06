# 01: 实现 Go 审核 HTTP API、//go:embed 静态托管与 --lan 令牌二维码

Status: resolved

## 目标

实现 `internal/server` 与 `disklens serve` 子命令，严格执行 `ADR-0002`（绝不提供删除/执行 API）。

## 任务要求

1. 实现只读查询与草稿保存 API：
   - `GET /api/overview`：返回实时 SSD 与外置盘 `DiskUsage`、`FDA`、`APFSSnapshots`、历史 **Snapshot** 元数据列表（`snapshot.ListMetas`）。
   - `GET /api/items`：汇总最新 **Snapshot**、**Growth Delta**、内置规则、**Agent Finding**、**Review Ignore** / **Bloat Watchdog** 及 **Execution History**（若存在）。
   - `GET /api/plan` 与 `POST /api/plan`：原子读写 `~/.local/share/disklens/plan.json`（限制请求体 <= 2 MiB，校验基础结构）。
   - `GET/POST/DELETE /api/ignore`：安全更新 `~/.config/disklens/config.yaml` 中的 **Review Ignore**（若配置文件损坏拒绝覆写）。
2. 实现 `--lan` 安全模式：
   - 默认仅监听 `127.0.0.1:8765`；
   - 加 `--lan` 时监听 `0.0.0.0`，生成 128-bit 随机一次性会话 Token，验证 `?token=`（首次校验后写入 `HttpOnly; SameSite=Strict` Cookie 或 Header），并在终端打印 Wi-Fi 局域网 URL 与 ASCII 二维码。
3. 预留 `internal/server/dist/.gitkeep` 并通过 `//go:embed dist/*` 嵌入编译后的前端，SPA 路由回退至 `index.html`。
4. 编写 `internal/server/server_test.go` 覆盖 Token 拦截（无 Token 返回 401）、计划保存读写与忽略规则增删。

## Comments

- 已实现 `internal/server`（`GET /api/overview`、`GET /api/items`、`GET/POST /api/plan`、`GET/POST/DELETE /api/ignore`、`GET/POST/DELETE /api/scan-exclude`、128-bit `--lan` 一次性随机 Token + `HttpOnly; SameSite=Strict` Cookie + 终端 UTF-8 二维码、`//go:embed all:dist` SPA 托管），并接入 `disklens serve [--lan] [--port]`；`internal/server/server_test.go` 全量通过。
