# M3 规格：事务级安全执行器 (`disklens apply`) 与标准 Agent Skill

目标是在终端闭环执行用户在 M2 看板保存的 **Cleanup Plan**，并提供开箱即用的 `skills/disklens/SKILL.md` 让 Claude Code / Antigravity / Codex / Cursor 等任意 Agent 协作完成全链路清理。

## 核心范围

1. **事务级执行器 (`internal/executor`)**：
   - 默认 `--dry-run`，仅显式传 `--apply` 且在终端通过确认后执行；
   - 硬编码 **Redline** 路径拦截 + 符号链接不穿透校验；
   - **Cold Backup**：外置盘余量预检（留 ≥2 GiB 安全余量）→ 按 FS 自适应（exFAT/FAT32 强制 BSD `tar` 打包，可选 `--gzip`）→ `tar -tf` 可读性验证 + SHA-256 → 增量写入 `manifest.json` 与可执行 `restore.sh` → 仅验证成功后才调用 `macos.TrashItem` 移走源路径；
   - 废纸篓清理统一调用 `macos.TrashItem`（Objective-C Foundation `trashItemAtURL`，严禁 `rm -rf`）；
   - **Direct CLI Purge** 严格命令白名单校验，禁止任意 shell 注入；
   - 执行后自动持久化 **Execution History**（`history.json`）并清理 `plan.json` 中已完成项。
2. **Agent 技能包 (`skills/disklens/SKILL.md`)**：
   - 定义标准协作 SOP：`disklens scan` → `disklens dossier` → Agent 语义验明正身并调用 `disklens import-findings` → `disklens serve --lan` 交由人类审核 → 用户确认后终端执行 `disklens apply`（先 dry-run 再 `--apply`）。
