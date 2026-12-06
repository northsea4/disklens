# disklens

开源、Agent-Native、人机共审、支持外置盘无损冷备与多轮渐进清理的 macOS 深度磁盘治理工具。

- **看清再动**：原生 `getattrlistbulk` 多线程扫描（几十秒扫完数百万文件），APFS 物理块统计 + 硬链接去重 + 自动避开虚拟挂载与云盘占位。
- **70% 避坑规则 + 30% Agent 语义取证**：内置重下成本分层与 `preserve` 保护白名单（自动保住 `~/.gradle/gradle.properties`、`modules-2`、JetBrains 代码索引等），未命中规则的不明大户可导出脱敏 `dossier` 交由任意 AI Agent 验明正身。
- **排除不失明 & 多快照趋势**：支持精确路径 / Glob / 规则 ID 审核忽略与膨胀唤醒阈值；多份 `.json.gz` 快照自动对比增长差值。
- **安全可回滚**：Web 看板与 AI Agent 无删权；正式清理默认走 macOS 原生废纸篓（`NSFileManager.trashItemAtURL`），不确定项支持先冷备至外置盘（exFAT 自动 `.tar` 打包 + SHA-256 校验 + 一键 `restore.sh`）。

## 快速开始（M1）

```bash
make build-go
./bin/disklens scan
./bin/disklens status
./bin/disklens dossier --top 20 --redact
./bin/disklens ignore add "~/dev/MAMP/db" --reason "本地业务库" --warn-above-gb 30 --warn-growth-gb 5
```

## 文档

- 领域术语表：[GLOSSARY.md](GLOSSARY.md)
- 总体架构：[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)
- 架构决策记录：[docs/adr/](docs/adr/)
- 后续里程碑规格与 Issue：[`.scratch/`](.scratch/)（详见 [docs/agents/issue-tracker.md](docs/agents/issue-tracker.md)）
