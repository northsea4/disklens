package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/northsea4/disklens/skills"
	"github.com/spf13/cobra"
)

const maxSkillFileBytes = 16 << 20 // 16 MiB

type skillCheckResult struct {
	Matched          bool   `json:"matched"`
	CLIVersion       string `json:"cli_version"`
	CLICommit        string `json:"cli_commit,omitempty"`
	Path             string `json:"path"`
	ExpectedSHA256   string `json:"expected_sha256"`
	ExpectedShortSHA string `json:"expected_short_sha"`
	ActualSHA256     string `json:"actual_sha256"`
	ActualShortSHA   string `json:"actual_short_sha"`
	Hint             string `json:"hint,omitempty"`
}

func newSkillCmd(home string) *cobra.Command {
	skillCmd := &cobra.Command{
		Use:   "skill",
		Short: "校验或导出当前 CLI 二进制内嵌的配套 SKILL.md",
	}

	var asJSON bool
	checkCmd := &cobra.Command{
		Use:   "check <path-to-SKILL.md>",
		Short: "校验指定 SKILL.md 是否与当前 CLI 内嵌版本一致",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true

			targetPath := expandHomePath(home, args[0])
			if targetPath == "" {
				return errors.New("SKILL.md 路径不能为空")
			}

			info, err := os.Stat(targetPath)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("文件不存在: %s", targetPath)
				}
				return fmt.Errorf("无法访问文件 %s: %w", targetPath, err)
			}
			if info.IsDir() {
				return fmt.Errorf("路径是目录而非 SKILL.md 文件: %s", targetPath)
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("路径不是普通文件: %s", targetPath)
			}
			if info.Size() > maxSkillFileBytes {
				return fmt.Errorf("文件过大（%d 字节，超过上限 %d 字节）: %s", info.Size(), maxSkillFileBytes, targetPath)
			}

			data, err := os.ReadFile(targetPath)
			if err != nil {
				return fmt.Errorf("读取文件失败 %s: %w", targetPath, err)
			}

			expectedSHA := skills.SHA256()
			expectedShort := skills.ShortSHA256()
			actualSHA := skills.HashBytes(data)
			actualShort := skills.ShortHash(actualSHA)
			matched := actualSHA == expectedSHA

			meta := currentBuildMeta()
			cliCommit := ""
			if meta.Commit != "" && meta.Commit != "none" {
				cliCommit = meta.Commit
			}

			res := skillCheckResult{
				Matched:          matched,
				CLIVersion:       meta.Version,
				CLICommit:        cliCommit,
				Path:             targetPath,
				ExpectedSHA256:   expectedSHA,
				ExpectedShortSHA: expectedShort,
				ActualSHA256:     actualSHA,
				ActualShortSHA:   actualShort,
			}
			if !matched {
				res.Hint = "当前 SKILL.md 与 CLI 内嵌版本不一致：可运行 `disklens skill print` 获取当前 CLI 精确契约，或同步更新 CLI 与 SKILL.md。"
			}

			out := cmd.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				if err := enc.Encode(res); err != nil {
					return err
				}
			} else if matched {
				fmt.Fprintf(out, "SKILL.md 校验一致（CLI %s，skill: %s，路径: %s）\n", meta.Version, expectedShort, targetPath)
			} else {
				fmt.Fprintf(out, "SKILL.md 校验不一致\n")
				fmt.Fprintf(out, "  CLI 版本: %s\n", meta.Version)
				fmt.Fprintf(out, "  文件路径: %s\n", targetPath)
				fmt.Fprintf(out, "  期望哈希: %s (%s)\n", expectedShort, expectedSHA)
				fmt.Fprintf(out, "  实际哈希: %s (%s)\n", actualShort, actualSHA)
				fmt.Fprintf(out, "  处理建议: %s\n", res.Hint)
			}

			if !matched {
				return fmt.Errorf("SKILL.md 校验不一致：期望 %s，实际 %s", expectedShort, actualShort)
			}
			return nil
		},
	}
	checkCmd.Flags().BoolVar(&asJSON, "json", false, "以 JSON 格式输出校验结果")

	printCmd := &cobra.Command{
		Use:   "print",
		Short: "将当前 CLI 二进制内嵌的配套 SKILL.md 原样输出到标准输出",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			_, err := cmd.OutOrStdout().Write(skills.Bytes())
			return err
		},
	}

	skillCmd.AddCommand(checkCmd, printCmd)
	return skillCmd
}
