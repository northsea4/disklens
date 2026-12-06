# 01: 修复 SaveFindings 静默覆写损坏文件及平行入口吞错

Status: ready-for-agent

## 背景

`internal/dossier/dossier.go:86` 的 `SaveFindings` 忽略了 `LoadFindings` 的错误（`existing, _ := LoadFindings(dataDir)`）。当 `findings.json` 因手工编辑或异常中断损坏时，再次执行 `disklens import-findings` 会用空 map 静默覆写既有全部 **Agent Finding**。同时 `cmd/disklens/main.go:141`（`status`）也吞掉了 `LoadFindings` 错误，与 `main.go:222`（`dossier`）行为不一致。

## 任务要求

1. `SaveFindings` 必须检查 `LoadFindings` 返回的错误，非 `os.ErrNotExist` 时直接报错中止（保留损坏原件供用户排查）。
2. `cmd/disklens/main.go` 的 `status` 命令同步处理 `LoadFindings` 错误（返回错误或显式告警）。
3. 补单测 `internal/dossier/dossier_test.go`：验证损坏的 `findings.json` 会拒绝写入且原文件内容保持不变。
