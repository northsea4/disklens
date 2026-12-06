# M2 规格：嵌入式 React/shadcn 多轮 Web 审核看板与局域网鉴权

在完成 `.scratch/m1-pre-release-fixes/` 后实施。目标是通过 `disklens serve [--lan] [--port 8765]` 提供内置于单二进制的现代 Web 审核界面，严格遵守 `docs/adr/0001` 与 `docs/adr/0002`（Web 端仅审核保存 **Cleanup Plan** 与管理 **Review Ignore**，严禁暴露任何删除执行接口）。

## 核心范围

1. **Go HTTP 服务 (`internal/server`)**：
   - `//go:embed dist/*` 托管 React 静态构建产物；
   - 默认仅绑定 `127.0.0.1`；传入 `--lan` 时绑定 `0.0.0.0`，生成一次性随机 Token，并在终端打印局域网 URL 与二维码（手机扫码直达）；
   - REST API：`GET /api/overview`（实时盘容量、外置卷列表与 FS 类型、历史 **Snapshot** 趋势列表）、`GET /api/items`（含 **Growth Delta**、**Review Ignore**、**Bloat Watchdog** 与 **Execution History** 状态）、`GET/POST /api/plan`（读写 `plan.json`）、`GET/POST/DELETE /api/ignore`（管理 `config.yaml` 忽略与阈值）、`GET/POST /api/scan-exclude`（管理扫描跳过）。
2. **React + Vite + Tailwind CSS + shadcn/ui 前端 (`web/`)**：
   - 深色原生工具风格，手机端（`<768px`）自动切卡片式排版与大触控按钮；
   - 分页视图：`全部待审` / `📈 增长排行 (Growth Delta)` / `🙈 已忽略 (含 Bloat Watchdog 唤醒徽标)` / `✅ 已处理 (Execution History)`；
   - 每条 **Review Item** 展示 **Physical Footprint**、**Growth Delta**、**Re-download Cost** 标签、活跃进程警告、Finder 本地化名称，以及四态决策按钮；**Direct CLI Purge** 项强制显式标黄提示「不进废纸篓」；
   - 支持下拉选择挂载的外置卷作为 **Cold Backup** 目标并实时校验余量预警（exFAT 自动提示 `.tar` 打包）。
