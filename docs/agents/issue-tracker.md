# Issue tracker: Local Markdown

本仓库的 Issue 与规格文档以 Markdown 文件形式存放在 `.scratch/` 目录下。

## 约定（Conventions）

- 每个功能独立一个目录：`.scratch/<feature-slug>/`
- 功能规格文档路径为：`.scratch/<feature-slug>/spec.md`
- 实现类 Issue 采用一票一文件，路径为 `.scratch/<feature-slug>/issues/<NN>-<slug>.md`（从 `01` 开始编号，禁止合并成单个 tickets 文件）
- 分流状态记录在每个 Issue 文件顶部附近的 `Status:` 行（状态值参见 `triage-labels.md`）
- 评论与讨论记录追加到文件末尾的 `## Comments` 标题下

## 当技能要求「publish to the issue tracker」时

在 `.scratch/<feature-slug>/` 下创建新文件（目录不存在时自动创建）。

## 当技能要求「fetch the relevant ticket」时

直接读取对应路径的文件；用户通常会直接提供路径或 Issue 编号。

## Wayfinding 操作

供 `/wayfinder` 使用。主 **map** 为一个文件，每张 **child** 工单对应一个独立文件。

- **Map**：`.scratch/<effort>/map.md`（包含 Notes / Decisions-so-far / Fog 正文）。
- **Child ticket**：`.scratch/<effort>/issues/NN-<slug>.md`（从 `01` 开始编号），正文中写明待解答问题。顶部用 `Type:` 记录工单类型（`research` / `prototype` / `grilling` / `task`），用 `Status:` 记录状态（`claimed` / `resolved`）。
- **Blocking**：文件顶部附近用 `Blocked by: NN, NN` 表示阻塞关系；当列出的所有编号文件状态均为 `resolved` 时解除阻塞。
- **Frontier**：扫描 `.scratch/<effort>/issues/` 中处于未解决、未阻塞且未被认领（unclaimed）的文件，按编号从小到大优先选取。
- **Claim**：开始处理前先将 `Status:` 设为 `claimed` 并保存。
- **Resolve**：在文件末尾的 `## Answer` 标题下追加结论，将 `Status:` 设为 `resolved`，然后在 `map.md` 的 Decisions-so-far 中追加一条上下文指针（要点 + 链接）。
