# Go + CGO 单二进制内嵌 Web UI

我们选择使用 Go 搭配轻量 CGO（C 调 macOS `getattrlistbulk` + Objective-C 调 Foundation `NSFileManager`），并将 React 审核前端通过 `//go:embed` 打进单个可执行文件，而不是采用 Rust 或独立 Swift `.app`。这样既保证了老款 Mac 上的快速编译、全版本 macOS 原生废纸篓（支持 Finder 放回原处）与零外部依赖，又让 CLI 能直接通过 Homebrew 分发并继承用户终端已有的 Full Disk Access 权限，省去独立 `.app` 的开发者公证门槛。

## Considered Options

- **Rust 单二进制**：运行性能相近，但对老旧开发机编译负担过重，迭代成本高。
- **原生 Swift / Electron `.app`**：桌面体验更像传统软件，但需要 \$99/年 Apple 开发者签名公证，且与终端 AI Agent（Claude Code / Codex / Antigravity）协作不如 CLI + `SKILL.md` 直接。
