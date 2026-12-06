# M1 封版前收敛规格（Pre-Release Hardening）

在进入 M2 Web 审核看板与 M3 执行器开发前，必须先收口 M1 `/pre-release-review` 检出的 4 个 P1 基础缺陷，确保 **Agent Finding**、**Review Ignore**、**Bloat Watchdog** 与 **Review Item** ID 稳定性具备可靠契约。

## 验收标准

- `CGO_ENABLED=1 go vet ./...` 与 `CGO_ENABLED=1 go test -race ./...` 全通过
- `findings.json` 损坏时拒绝静默覆写并报错中止
- **Agent Finding** 合并后完整接入 **Review Ignore** 与 **Bloat Watchdog**，并按 **Physical Footprint** 降序排列
- `MobileSync` 归入内置保护与非卸载残留范围；项目构建产物 **Review Item** ID 与排序无关、跨多轮稳定
