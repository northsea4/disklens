# 03: 编写标准 Agent Skill (skills/disklens/SKILL.md) 与真机端到端验收

Status: resolved
Blocked by: 02

## 目标

交付可复用的 Agent Skill 并完成从编译到多轮审核的完整端到端验收。

## 任务要求

1. 编写 `skills/disklens/SKILL.md`：
   - 清晰声明触发场景、安全铁律（AI 绝不替用户运行 `--apply` 除非得到明确书面确认）、标准 5 步工作流（`scan` → `dossier` → 语义取证写 `findings.json` → `import-findings` → `serve --lan` 人工审核 → 终端预演与执行）。
2. 更新根 `README.md` 与 `Makefile`（确保 `make build` 一条命令构建前端 + Go 单二进制，附 Homebrew/源码安装说明）。
3. 端到端真机验收：
   - `make build && CGO_ENABLED=1 go test -race ./...` 全绿；
   - 真实跑通 `scan` → `dossier` → `import-findings` → `serve --lan`（手机验证）→ `apply`（dry-run）→ 历史分页与忽略膨胀唤醒全流程。

## Comments

- 已编写 `skills/disklens/SKILL.md` 并更新根 `README.md` 与 `Makefile`（`pnpm` 构建前端 + Go 单二进制 `make build`）；在隔离临时目录完成 `scan` → `status` → `dossier` → `import-findings` → `ignore` → `serve --lan`（401 鉴权拦截、Cookie 会话、内嵌前端与 API 读写）→ `apply`（`dry-run`）全链路端到端验证，并保持宿主机个人目录与真实废纸篓零污染。
