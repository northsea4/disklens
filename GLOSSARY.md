# disklens

面向 macOS 的 Agent-Native 深度磁盘透视与人机共审清理领域模型，涵盖采集、语义取证、多轮审核、分级排除与可回滚执行。

## Language

### 采集与快照

**Snapshot（快照）**:
在某一时间点对本机磁盘占用与系统上下文的只读记录，持久化保存以支持历史对比与 Web 看板多快照切换；按范围分为 **全盘快照（`full`）** 与 **定向快照（`targeted`）**，两者独立配额淘汰、互不污染基线。
_Avoid_: Scan dump, report cache, backup image

**Growth Delta（增长差值）**:
同一路径在当前 **Snapshot** 与前一份同范围匹配 **Snapshot**（全盘对比前一份全盘，定向对比相同目标集合的前一份定向）之间的物理磁盘占用变化量，用于定位持续膨胀的目录。
_Avoid_: Diff size, size change

**Physical Footprint（物理占用）**:
文件或目录在 APFS 磁盘上实际分配的物理块字节数（已去除硬链接重复计数与稀疏文件虚报）。
_Avoid_: Apparent size, logical size

### 规则、取证与审核

**Review Item（待审项）**:
由内置规则、构建产物探测、卸载残留探测、**Agent Finding** 或定向扫描未归类候选（`targeted`）生成的一条可审核磁盘清理候选记录。
_Avoid_: Cleanup entry, target, junk item

**Rule（规则）**:
声明某类已知路径、保留白名单、**Re-download Cost** 与默认处置方式的社区或用户自定义匹配定义。
_Avoid_: Filter, preset, cleaner script

**Re-download Cost（重下成本）**:
清理某 **Review Item** 后重新获取或重建它所需的网络与时间代价，分为 `zero`、`low`、`high` 与 `irreplaceable` 四档。
_Avoid_: Rebuild time, recovery difficulty

**Dossier（取证包）**:
从最新 **Snapshot** 中筛选出的、尚未被 **Rule** 或既有 **Agent Finding** 解释的脱敏目录元数据集合，供外部 AI Agent 分析使用。
_Avoid_: Prompt payload, unknown list, raw scan

**Agent Finding（Agent 取证结论）**:
外部 AI Agent 阅读 **Dossier** 后输出并按路径持久化的语义解释与风险分级，可在后续 **Snapshot** 中跨轮复用。
_Avoid_: AI comment, LLM note, annotation

### 排除与唤醒

**Review Ignore（审核忽略）**:
用户对指定路径、通配模式或 **Rule** 设定的暂不清理标记；被忽略项仍会参与扫描并统计真实 **Physical Footprint**，收归独立视图随时可查。
_Avoid_: Whitelist, hide, blacklist

**Bloat Watchdog（膨胀唤醒）**:
附加在 **Review Ignore** 上的体积上限或 **Growth Delta** 警戒线，触发时将被忽略项重新浮回待审视图提醒用户复核。
_Avoid_: Alert rule, size trigger

**Scan Exclude（扫描跳过）**:
在遍历文件系统阶段即直接跳过的路径列表，仅用于防虚拟挂载点挂起、云盘占位触发下载或隐私隔离，不统计体积。
_Avoid_: Ignore list, skip filter

### 计划与执行

**Cleanup Plan（清理计划）**:
用户在审核看板中确认并导出的待执行决策集合，明确划分冷备项、废纸篓项与直清命令项。
_Avoid_: Action queue, delete list

**Cold Backup（冷备归档）**:
针对不确定但占空间的 **Review Item**，在移除源目录前先打包至外置卷、校验完整性并生成一键还原脚本的保护动作。
_Avoid_: Copy, move to external, sync

**Direct CLI Purge（官方 CLI 直清）**:
通过白名单内的工具官方命令直接释放磁盘空间的操作，**不经过系统废纸篓**且不可从废纸篓放回。
_Avoid_: Shell cleanup, force delete

**Redline（红线路径）**:
系统或个人核心数据目录的硬编码禁删边界，无论 **Cleanup Plan** 内容如何均拒绝执行删除。
_Avoid_: Protected folder, safe guard

**Execution History（多轮执行历史）**:
历次清理与 **Cold Backup** 的持久化审计记录，用于在多轮渐进清理中区分已处理项与待审项。
_Avoid_: Audit log, run cache
