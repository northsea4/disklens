# Domain Docs

规范工程技能在探索本代码库时应如何读取与遵循领域文档。本仓库采用 **single-context（单上下文）** 布局。

## 探索代码前先读这些文件

- 仓库根目录的 **`GLOSSARY.md`**；若存在 **`GLOSSARY-MAP.md`**，则按其中指向读取相关上下文的 `GLOSSARY.md`。
- **`docs/adr/`**：阅读与当前改动区域相关的架构决策记录（ADR）；若是多上下文仓库，同时检查 `src/<context>/docs/adr/`。

如果上述文件尚未存在，**静默继续即可**——不要提示它们缺失，也不要主动建议提前创建。`/domain-modeling` 技能（可通过 `/grill-with-docs` 和 `/improve-codebase-architecture` 触发）会在术语或架构决策真正落定后按需创建。

## 目录结构

单上下文仓库（本仓库当前采用）：

```
/
├── GLOSSARY.md
├── docs/adr/
│   ├── 0001-event-sourced-orders.md
│   └── 0002-postgres-for-write-model.md
└── internal/
```

多上下文仓库（仅当根目录存在 `GLOSSARY-MAP.md` 时适用）：

```
/
├── GLOSSARY-MAP.md
├── docs/adr/                          ← 系统级架构决策
└── src/
    ├── ordering/
    │   ├── GLOSSARY.md
    │   └── docs/adr/                  ← 上下文级架构决策
    └── billing/
        ├── GLOSSARY.md
        └── docs/adr/
```

## 遵循术语表词汇

输出中提及领域概念（包括 Issue 标题、重构建议、排查假设、测试命名等）时，严格使用 `GLOSSARY.md` 中定义的术语，不要漂移到术语表明确避免的同义词。

如果所需的领域概念不在术语表中，说明可能引入了项目未使用的词汇（需重新审视），或存在真实的领域缺口（记录下来供 `/domain-modeling` 补齐）。

## 标出 ADR 冲突

如果输出方案与现有 ADR 冲突，必须显式指出，禁止静默覆盖：

> _与 ADR-0007（事件溯源订单）冲突，但值得重新讨论，因为……_
