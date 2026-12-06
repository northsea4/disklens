# disklens 架构设计文档

> **定位**：开源、Agent-Native、人机共审、支持外置盘无损冷备与多轮渐进清理的 macOS 深度磁盘治理工具。

## 1. 核心原则

1. **看清再动，AI 无删权**：AI Agent 仅负责读取脱敏取证包与解释不明目录；Web 看板仅负责人工审核与保存计划；真正执行必须在本机终端 `--apply` 显式确认。
2. **四态决策**：保留 / 外置盘冷备后清理 / 移入系统废纸篓 / 官方 CLI 直接释放（强制显式标注不进废纸篓）。
3. **重下成本优先**：精细区分「零重下成本」与「高重下成本」，通过 `preserve` 白名单保护配置文件（如 `~/.gradle/gradle.properties`、`modules-2`）。
4. **多快照与增长追踪**：每次扫描保存压缩快照（`.json.gz`），支持历史增长 Diff、清理前后对比与忽略项「膨胀唤醒」。
5. **排除不失明**：默认审核忽略（Ignore）依然扫描真实体积并收录到「已忽略」分页，随时可查、可恢复或设膨胀阈值。

## 2. 目录与数据布局

```text
~/.config/disklens/
└── config.yaml                     # 两层排除规则（ignore + scan_exclude）、默认外置盘设置

~/.local/share/disklens/
├── snapshots/
│   ├── 2026-12-06T16-20-00.json.gz # 压缩历史快照（单份 ~100-300KB，默认保留最新 20 份）
│   └── latest.json.gz -> ...       # 指向最新快照
├── findings.json                   # Agent 语义取证结论（按路径持久化，跨快照复用）
├── plan.json                       # 当前待审核/待执行清理计划
└── history.json                    # 多轮执行与冷备归档审计日志
```

## 3. 四层解耦架构

1. **采集与系统桥接层 (`internal/scanner`, `internal/macos`)**
   - CGO 封装 macOS 原生 `getattrlistbulk()` 多线程扫描器：`fstat(st_dev)` 严防跨挂载（自动跳过 NFS/SMB/OrbStack/外置盘）、APFS 物理块统计（`ATTR_FILE_ALLOCSIZE`）、硬链接 inode 去重。
   - Objective-C/Foundation `NSFileManager trashItemAtURL`：兼容所有 macOS 版本的原生废纸篓（支持 Finder「放回原处」）。
   - 系统上下文采集：Full Disk Access 自检、APFS 本地快照、已安装 `.app` Bundle ID 与 `Containers` 本地化中文显示名映射、外置盘文件系统检测（exFAT/APFS/NTFS）、活跃进程检测。
2. **规则与取证层 (`internal/rules`, `internal/config`, `internal/snapshot`, `internal/dossier`)**
   - 内嵌 YAML 社区规则库（`rules/*.yaml`）+ 自动探测 `~/dev` 等目录内的可重建构建产物。
   - 多快照管理器：加载最新快照与上一份快照计算每条路径的 `delta_bytes` 增长量；自动触发忽略项膨胀唤醒（`warn_above_gb` / `warn_growth_gb`）。
   - `dossier` 取证包导出：将未被规则覆盖且未被 `findings.json` 解释的 Top-N 不明大户打包成轻量脱敏 JSON，供任意 Agent 通过 `SKILL.md` 分析并写回 `findings.json`。
3. **多轮审核看板 (`web/` + `internal/server`)**
   - React + Vite + Tailwind CSS + shadcn/ui，构建后通过 `//go:embed` 打进单二进制。
   - 默认监听 `127.0.0.1`；`--lan` 模式自动生成一次性随机 Token 与终端二维码，手机扫码审核直存 `plan.json`。
4. **事务级安全执行层 (`internal/executor`)**
   - 默认 `--dry-run`，硬编码红线路径拦截，CLI 专清命令严格白名单校验。
   - 冷备自动适配外置盘文件系统：exFAT/FAT32 强制 `tar` 无损打包（保留权限/软链/xattrs）+ `tar -tf` 校验 + SHA-256 + `manifest.json` + 一键 `restore.sh`，验证通过才移入废纸篓。
   - 执行完毕自动写入 `history.json`、清理已完成计划项并提示刷新看板。

## 4. 里程碑

- **M1**：Go + CGO 原生扫描器与废纸篓桥接、系统上下文采集、多快照存储与 Diff、两层排除配置、内置 25+ 防踩坑 YAML 规则、`dossier` 导出、CLI 核心命令与单测。
- **M2**：React + Tailwind + shadcn/ui 多轮 Web 审核看板（含移动端卡片、忽略与膨胀唤醒分页、增长趋势、局域网 Token/二维码）与 `//go:embed` 单二进制集成。
- **M3**：事务级 `apply` 执行器（冷备校验/`restore.sh`/原生废纸篓/白名单 CLI/多轮历史刷新）+ `skills/disklens/SKILL.md` 真机闭环验收。
