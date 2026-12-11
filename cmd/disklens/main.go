package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/northsea4/disklens/internal/config"
	"github.com/northsea4/disklens/internal/dossier"
	"github.com/northsea4/disklens/internal/executor"
	"github.com/northsea4/disklens/internal/macos"
	"github.com/northsea4/disklens/internal/plan"
	"github.com/northsea4/disklens/internal/rules"
	"github.com/northsea4/disklens/internal/scanner"
	"github.com/northsea4/disklens/internal/server"
	"github.com/northsea4/disklens/internal/snapshot"
	"github.com/northsea4/disklens/skills"
	"github.com/spf13/cobra"
)

const gib = 1024.0 * 1024.0 * 1024.0

var (
	version     = "dev"
	commit      = "none"
	date        = "unknown"
	flagConfig  string
	flagDataDir string
)

type buildMeta struct {
	Version  string
	Commit   string
	Date     string
	SkillSHA string
}

func resolveBuildMeta(ver, rev, built string, bi *debug.BuildInfo) buildMeta {
	m := buildMeta{
		Version: strings.TrimSpace(ver),
		Commit:  strings.TrimSpace(rev),
		Date:    strings.TrimSpace(built),
	}
	if m.Version == "" {
		m.Version = "dev"
	}
	if m.Commit == "" {
		m.Commit = "none"
	}
	if m.Date == "" {
		m.Date = "unknown"
	}
	if bi != nil {
		if m.Version == "dev" && isUsableModuleVersion(bi.Main.Version) {
			m.Version = bi.Main.Version
		}
		var vcsRev, vcsTime string
		var vcsDirty bool
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				vcsRev = s.Value
			case "vcs.time":
				vcsTime = s.Value
			case "vcs.modified":
				vcsDirty = s.Value == "true"
			}
		}
		if m.Commit == "none" && vcsRev != "" {
			if len(vcsRev) > 7 {
				vcsRev = vcsRev[:7]
			}
			if vcsDirty {
				vcsRev += "-dirty"
			}
			m.Commit = vcsRev
		}
		if m.Date == "unknown" && vcsTime != "" {
			m.Date = vcsTime
		}
	}
	return m
}

func isUsableModuleVersion(v string) bool {
	if v == "" || v == "(devel)" || strings.HasSuffix(v, "+dirty") {
		return false
	}
	// Ignore Go toolchain pseudo-versions (e.g. v0.0.0-20261206155216-d7c0376db55d or v0.1.1-0.2026...-abcdef123456)
	// so local untagged builds stay cleanly labeled as "dev" instead of duplicating commit info.
	if strings.HasPrefix(v, "v0.0.0-") {
		return false
	}
	if idx := strings.LastIndex(v, "-"); idx > 0 && len(v)-idx-1 == 12 {
		// Check for 12-hex revision suffix preceded by a 14-digit timestamp segment.
		rest := v[:idx]
		rev := v[idx+1:]
		if isHexString(rev) {
			if sep := strings.LastIndexAny(rest, "-."); sep >= 0 && len(rest)-sep-1 == 14 && isDigitString(rest[sep+1:]) {
				return false
			}
		}
	}
	return true
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return len(s) > 0
}

func isDigitString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return len(s) > 0
}

func currentBuildMeta() buildMeta {
	bi, _ := debug.ReadBuildInfo()
	m := resolveBuildMeta(version, commit, date, bi)
	m.SkillSHA = skills.ShortSHA256()
	return m
}

func formatVersionString(m buildMeta) string {
	var parts []string
	if m.Commit != "" && m.Commit != "none" {
		parts = append(parts, "commit: "+m.Commit)
	}
	if m.Date != "" && m.Date != "unknown" {
		parts = append(parts, "built: "+m.Date)
	}
	if m.SkillSHA != "" {
		parts = append(parts, "skill: "+m.SkillSHA)
	}
	if len(parts) == 0 {
		return m.Version
	}
	return fmt.Sprintf("%s (%s)", m.Version, strings.Join(parts, ", "))
}

func main() {
	home, _ := os.UserHomeDir()
	rootCmd := newRootCmd(home)

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

func newRootCmd(home string) *cobra.Command {
	rootCmd := &cobra.Command{
		Use:           "disklens",
		Short:         "面向 macOS 的深度磁盘透视与人机共审安全清理工具",
		Version:       formatVersionString(currentBuildMeta()),
		SilenceErrors: true,
	}
	rootCmd.PersistentFlags().StringVar(&flagConfig, "config", config.DefaultConfigPath(home), "config.yaml 配置文件路径")
	rootCmd.PersistentFlags().StringVar(&flagDataDir, "data-dir", config.DefaultDataDir(home), "数据目录路径（存放快照、结论、计划与历史）")

	rootCmd.AddCommand(
		newScanCmd(home),
		newStatusCmd(home),
		newDossierCmd(home),
		newFindingsCmd(home),
		newImportFindingsCmd(),
		newPlanCmd(home),
		newIgnoreCmd(),
		newServeCmd(home),
		newApplyCmd(home),
		newSkillCmd(home),
	)

	configureChineseCLI(rootCmd)
	return rootCmd
}

const chineseUsageTemplate = `用法:{{if .Runnable}}
  {{.UseLine}}{{end}}{{if .HasAvailableSubCommands}}
  {{.CommandPath}} [命令]{{end}}{{if gt (len .Aliases) 0}}

别名:
  {{.NameAndAliases}}{{end}}{{if .HasExample}}

示例:
{{.Example}}{{end}}{{if .HasAvailableSubCommands}}{{$cmds := .Commands}}{{if eq (len .Groups) 0}}

可用命令:{{range $cmds}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{rpad .Name .NamePadding }} {{.Short}}{{end}}{{end}}{{else}}{{range $group := .Groups}}

{{.Title}}{{range $cmds}}{{if (and (eq .GroupID $group.ID) (or .IsAvailableCommand (eq .Name "help")))}}
  {{rpad .Name .NamePadding }} {{.Short}}{{end}}{{end}}{{end}}{{if not .AllChildCommandsHaveGroup}}

其他命令:{{range $cmds}}{{if (and (eq .GroupID "") (or .IsAvailableCommand (eq .Name "help")))}}
  {{rpad .Name .NamePadding }} {{.Short}}{{end}}{{end}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

参数:
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

全局参数:
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasHelpSubCommands}}

附加帮助主题:{{range .Commands}}{{if .IsAdditionalHelpTopicCommand}}
  {{rpad .CommandPath .CommandPathPadding}} {{.Short}}{{end}}{{end}}{{end}}{{if .HasAvailableSubCommands}}

使用 "{{.CommandPath}} [命令] --help" 查看子命令的详细说明。{{end}}
`

func configureChineseCLI(root *cobra.Command) {
	root.SetVersionTemplate("disklens {{.Version}}\n")
	root.SetUsageTemplate(chineseUsageTemplate)
	root.InitDefaultHelpCmd()
	root.InitDefaultCompletionCmd()
	root.InitDefaultVersionFlag()
	if f := root.Flags().Lookup("version"); f != nil {
		f.Usage = "显示版本号"
	}

	for _, c := range root.Commands() {
		switch c.Name() {
		case "help":
			c.Use = "help [命令]"
			c.Short = "查看任意子命令的帮助说明"
			c.Long = "显示指定命令的详细用法与参数说明。"
		case "completion":
			c.Short = "生成指定 Shell 的自动补全脚本"
			c.Long = "生成 bash、zsh、fish 或 powershell 的命令行自动补全脚本。"
			for _, sub := range c.Commands() {
				switch sub.Name() {
				case "bash":
					sub.Short = "生成 bash 自动补全脚本"
				case "zsh":
					sub.Short = "生成 zsh 自动补全脚本"
				case "fish":
					sub.Short = "生成 fish 自动补全脚本"
				case "powershell":
					sub.Short = "生成 powershell 自动补全脚本"
				}
			}
		}
	}

	var setHelpFlag func(*cobra.Command)
	setHelpFlag = func(c *cobra.Command) {
		c.InitDefaultHelpFlag()
		if f := c.Flags().Lookup("help"); f != nil {
			f.Usage = "显示帮助信息"
		}
		for _, sub := range c.Commands() {
			setHelpFlag(sub)
		}
	}
	setHelpFlag(root)
}

type targetedScanReport struct {
	SnapshotID  string              `json:"snapshot_id,omitempty"`
	GeneratedAt string              `json:"generated_at"`
	Targets     []string            `json:"targets"`
	ElapsedMs   float64             `json:"elapsed_ms"`
	TotalPhys   uint64              `json:"total_phys"`
	TotalApp    uint64              `json:"total_app"`
	TotalFiles  uint64              `json:"total_files"`
	TotalDirs   uint64              `json:"total_dirs"`
	Errors      uint64              `json:"errors"`
	TopDirs     []scanner.DirEntry  `json:"top_dirs"`
	TopFiles    []scanner.FileEntry `json:"top_files"`
}

func formatBytes(b uint64) string {
	const (
		kib = 1024.0
		mib = 1024.0 * 1024.0
	)
	fb := float64(b)
	switch {
	case fb >= gib:
		return fmt.Sprintf("%.2f GiB", fb/gib)
	case fb >= mib:
		return fmt.Sprintf("%.2f MiB", fb/mib)
	case fb >= kib:
		return fmt.Sprintf("%.1f KiB", fb/kib)
	default:
		return fmt.Sprintf("%d B", b)
	}
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".disklens-tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func buildTargetedScanReport(targeted *scanner.TargetedScanResult, topN int) targetedScanReport {
	targets := make([]string, len(targeted.Targets))
	copy(targets, targeted.Targets)

	res := targeted.Result
	if res == nil {
		res = &scanner.ScanResult{}
	}

	dirs := make([]scanner.DirEntry, len(res.Dirs))
	copy(dirs, res.Dirs)
	sort.Slice(dirs, func(i, j int) bool {
		if dirs[i].Phys != dirs[j].Phys {
			return dirs[i].Phys > dirs[j].Phys
		}
		return dirs[i].Path < dirs[j].Path
	})
	if len(dirs) > topN {
		dirs = dirs[:topN]
	}

	files := make([]scanner.FileEntry, len(res.LargeFiles))
	copy(files, res.LargeFiles)
	sort.Slice(files, func(i, j int) bool {
		if files[i].Phys != files[j].Phys {
			return files[i].Phys > files[j].Phys
		}
		return files[i].Path < files[j].Path
	})
	if len(files) > topN {
		files = files[:topN]
	}

	return targetedScanReport{
		GeneratedAt: time.Now().Format(time.RFC3339),
		Targets:     targets,
		ElapsedMs:   res.ElapsedMs,
		TotalPhys:   res.TotalPhys,
		TotalApp:    res.TotalApp,
		TotalFiles:  res.TotalFiles,
		TotalDirs:   res.TotalDirs,
		Errors:      res.Errors,
		TopDirs:     dirs,
		TopFiles:    files,
	}
}

func newScanCmd(home string) *cobra.Command {
	var minDirMB, minFileMB uint64
	var threads int
	var scanPaths []string
	var topN int
	var asJSON bool
	var outputPath string
	var noSave bool
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "执行高速只读 APFS 磁盘扫描（全盘保存压缩快照，或 --path 定向扫描并默认保存定向快照）",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(scanPaths) == 0 {
				if asJSON || strings.TrimSpace(outputPath) != "" {
					return fmt.Errorf("--json 与 -o/--output 仅支持配合 --path 定向扫描使用")
				}
				if noSave {
					return fmt.Errorf("--no-save 仅支持配合 --path 定向扫描使用")
				}
			} else {
				if topN <= 0 {
					return fmt.Errorf("--top 必须大于 0（当前为 %d）", topN)
				}
			}

			cfg, err := config.Load(flagConfig)
			if err != nil {
				return err
			}

			// 定向扫描模式：默认采集轻量系统上下文并写入独立配额的定向快照，--no-save 可跳过落盘
			if len(scanPaths) > 0 {
				minDirBytes := uint64(1 * 1024 * 1024)
				if cmd.Flags().Changed("min-dir-mb") {
					if minDirMB == 0 {
						minDirBytes = 1
					} else {
						minDirBytes = minDirMB * 1024 * 1024
					}
				}
				minFileBytes := uint64(10 * 1024 * 1024)
				if cmd.Flags().Changed("min-file-mb") {
					if minFileMB == 0 {
						minFileBytes = 1
					} else {
						minFileBytes = minFileMB * 1024 * 1024
					}
				}

				var onProgress func(string)
				if !asJSON {
					errOut := cmd.ErrOrStderr()
					onProgress = func(msg string) { fmt.Fprintln(errOut, "  "+msg) }
				}

				targetedRes, err := scanner.ScanTargeted(scanner.TargetedScanOptions{
					HomeDir:      home,
					Paths:        scanPaths,
					ScanExcludes: cfg.ScanExclude,
					MinDirBytes:  minDirBytes,
					MinFileBytes: minFileBytes,
					Threads:      threads,
					OnProgress:   onProgress,
				})
				if err != nil {
					return err
				}

				report := buildTargetedScanReport(targetedRes, topN)
				var savedSnapPath string
				if !noSave {
					sysCtx := macos.CollectLightContext(home)
					snap := &snapshot.Snapshot{
						Scope:   snapshot.ScopeTargeted,
						Targets: append([]string(nil), targetedRes.Targets...),
						System:  sysCtx,
						Scan:    *targetedRes.Result,
					}
					savedSnapPath, err = snapshot.Save(flagDataDir, snap, cfg.MaxSnapshots)
					if err != nil {
						return fmt.Errorf("保存定向快照失败: %w", err)
					}
					report.SnapshotID = snap.ID
				}

				var jsonBytes []byte
				if asJSON || strings.TrimSpace(outputPath) != "" {
					raw, err := json.MarshalIndent(report, "", "  ")
					if err != nil {
						return err
					}
					jsonBytes = append(raw, '\n')
				}
				if strings.TrimSpace(outputPath) != "" {
					if err := writeFileAtomic(outputPath, jsonBytes); err != nil {
						return fmt.Errorf("写入定向扫描 JSON 报告失败: %w", err)
					}
				}

				out := cmd.OutOrStdout()
				if asJSON {
					_, err := out.Write(jsonBytes)
					return err
				}

				if noSave {
					fmt.Fprintf(out, "定向扫描完成（未写入历史快照，--no-save）\n")
				} else {
					fmt.Fprintf(out, "定向扫描完成\n")
					if fi, err := os.Stat(savedSnapPath); err == nil {
						fmt.Fprintf(out, "  定向快照已保存：%s（%s，gzip 压缩后 %.1f KiB）\n", report.SnapshotID, savedSnapPath, float64(fi.Size())/1024.0)
					} else {
						fmt.Fprintf(out, "  定向快照已保存：%s\n", report.SnapshotID)
					}
				}
				fmt.Fprintf(out, "  扫描目标：%s\n", strings.Join(report.Targets, ", "))
				fmt.Fprintf(out, "  总物理占用：%s（逻辑大小 %s）\n", formatBytes(report.TotalPhys), formatBytes(report.TotalApp))
				fmt.Fprintf(out, "  文件数：%d · 目录数：%d · 耗时：%.2f 秒 · 错误数：%d\n",
					report.TotalFiles, report.TotalDirs, report.ElapsedMs/1000.0, report.Errors)

				fmt.Fprintf(out, "\nTop %d 最大子目录：\n", topN)
				if len(report.TopDirs) == 0 {
					fmt.Fprintf(out, "  （无超过阈值的子目录）\n")
				} else {
					for i, d := range report.TopDirs {
						fmt.Fprintf(out, "  %2d. %10s  (%d 个文件)  %s\n", i+1, formatBytes(d.Phys), d.Files, d.Path)
					}
				}

				fmt.Fprintf(out, "\nTop %d 最大单文件：\n", topN)
				if len(report.TopFiles) == 0 {
					fmt.Fprintf(out, "  （无超过阈值的单文件）\n")
				} else {
					for i, f := range report.TopFiles {
						fmt.Fprintf(out, "  %2d. %10s  %s\n", i+1, formatBytes(f.Phys), f.Path)
					}
				}

				if strings.TrimSpace(outputPath) != "" {
					fmt.Fprintf(out, "\nJSON 报告已保存至：%s\n", outputPath)
				}
				if !noSave && report.SnapshotID != "" {
					fmt.Fprintf(out, "\n下一步：\n")
					fmt.Fprintf(out, "  导出 AI 取证包：disklens dossier --snapshot %s\n", report.SnapshotID)
					fmt.Fprintf(out, "  打开 Web 审核 ：disklens serve --snapshot %s\n", report.SnapshotID)
				}
				return nil
			}

			fmt.Println("正在采集 macOS 系统上下文（完全磁盘访问权限、APFS 本地快照、已装应用、外置卷）...")
			sysCtx := macos.CollectContext(home)
			if !sysCtx.FDA.Granted {
				fmt.Printf("  [!] 未完整授予完全磁盘访问权限（被拒路径：%v）。\n", sysCtx.FDA.Denied)
				fmt.Println("      提示：请在「系统设置 -> 隐私与安全性 -> 完全磁盘访问权限」中为当前终端授权。")
			} else {
				fmt.Printf("  [通过] 已授予完全磁盘访问权限 · 已识别 %d 个已装应用 · %d 个本地化容器目录\n",
					len(sysCtx.InstalledApps), len(sysCtx.ContainerNames))
			}

			res, err := scanner.ScanMacOS(scanner.SystemScanOptions{
				HomeDir:      home,
				ScanIncludes: cfg.ScanInclude,
				ScanExcludes: cfg.ScanExclude,
				MinDirBytes:  minDirMB * 1024 * 1024,
				MinFileBytes: minFileMB * 1024 * 1024,
				Threads:      threads,
				OnProgress:   func(msg string) { fmt.Println("  " + msg) },
			})
			if err != nil {
				return err
			}

			snap := &snapshot.Snapshot{
				Scope:     snapshot.ScopeFull,
				CreatedAt: time.Now().Format(time.RFC3339),
				System:    sysCtx,
				Scan:      *res,
			}
			outPath, err := snapshot.Save(flagDataDir, snap, cfg.MaxSnapshots)
			if err != nil {
				return err
			}
			fi, _ := os.Stat(outPath)
			fmt.Printf("\n[完成] 已扫描 %d 个文件（物理占用 %.2f GiB），耗时 %.1f 秒\n",
				res.TotalFiles, float64(res.TotalPhys)/gib, res.ElapsedMs/1000.0)
			if fi != nil {
				fmt.Printf("       快照已保存：%s（gzip 压缩后 %.1f KiB）\n", outPath, float64(fi.Size())/1024.0)
			}
			fmt.Printf("       系统盘 SSD：已用 %.1f / %.1f GiB（%.1f%%），可用 %.1f GiB\n",
				float64(sysCtx.RootDisk.UsedBytes)/gib,
				float64(sysCtx.RootDisk.TotalBytes)/gib,
				sysCtx.RootDisk.UsedPct,
				float64(sysCtx.RootDisk.FreeBytes)/gib,
			)
			for _, v := range sysCtx.ExternalVolumes {
				fmt.Printf("       外置卷：%s（%s）— 可用 %.1f GiB / 总计 %.1f GiB\n",
					v.Path, v.FSType, float64(v.FreeBytes)/gib, float64(v.TotalBytes)/gib)
			}
			if len(sysCtx.APFSSnapshots) > 0 {
				fmt.Printf("       检测到 APFS 本地快照：%d 个\n", len(sysCtx.APFSSnapshots))
			}
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&scanPaths, "path", nil, "定向扫描指定目录（可重复传入；默认保存为独立配额的定向快照）")
	cmd.Flags().BoolVar(&noSave, "no-save", false, "定向扫描时不写入历史快照，仅输出结果（需配合 --path）")
	cmd.Flags().IntVar(&topN, "top", 20, "定向扫描时展示的 Top 目录与 Top 单文件条数")
	cmd.Flags().BoolVar(&asJSON, "json", false, "定向扫描时以纯 JSON 格式输出至标准输出（需配合 --path）")
	cmd.Flags().StringVarP(&outputPath, "output", "o", "", "定向扫描时将 JSON 报告写入指定文件（需配合 --path）")
	cmd.Flags().Uint64Var(&minDirMB, "min-dir-mb", 25, "快照中保留的最小目录体积（MiB；定向扫描默认 1 MiB）")
	cmd.Flags().Uint64Var(&minFileMB, "min-file-mb", 100, "单独记录的最小大文件体积（MiB；定向扫描默认 10 MiB）")
	cmd.Flags().IntVar(&threads, "threads", 12, "并发扫描工作线程数")
	return cmd
}

func newStatusCmd(home string) *cobra.Command {
	var snapshotID string
	cmd := &cobra.Command{
		Use:   "status",
		Short: "查看磁盘空间摘要、历史快照数量与规则评估高亮",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(flagConfig)
			if err != nil {
				return err
			}
			var current *snapshot.Snapshot
			if strings.TrimSpace(snapshotID) != "" {
				current, err = snapshot.LoadByID(flagDataDir, strings.TrimSpace(snapshotID))
			} else {
				current, err = snapshot.LoadLatest(flagDataDir)
			}
			if err != nil {
				return err
			}
			prev, err := snapshot.LoadPreviousFor(flagDataDir, current)
			if err != nil {
				return err
			}
			metas, err := snapshot.ListMetas(flagDataDir)
			if err != nil {
				return err
			}
			var fullCnt, targetedCnt int
			for _, m := range metas {
				if m.Scope == snapshot.ScopeTargeted {
					targetedCnt++
				} else {
					fullCnt++
				}
			}

			deltas := snapshot.ComputeDirDeltas(prev, current)
			userRulesDir := filepath.Join(filepath.Dir(flagConfig), "rules")
			ruleList, err := rules.LoadAll(userRulesDir)
			if err != nil {
				return err
			}
			items, covered := rules.Evaluate(current, deltas, cfg, ruleList)
			findingsDoc, err := loadFindingsDoc(flagDataDir)
			if err != nil {
				return err
			}
			cached, err := dossier.LoadFindings(flagDataDir)
			if err != nil {
				return err
			}
			items = dossier.MergeFindings(items, current, deltas, cfg, cached)
			if current.EffectiveScope() == snapshot.ScopeTargeted {
				items = dossier.AppendTargetedCandidates(items, current, deltas, cfg, cached, 50)
			}

			var safeB, revB, ignB uint64
			var pendingCnt, ignCnt, wakeCnt int
			for _, it := range items {
				if it.Ignored && it.WakeReason == "" {
					ignCnt++
					ignB += it.PhysBytes
					continue
				}
				if it.WakeReason != "" {
					wakeCnt++
				}
				pendingCnt++
				if it.Risk == "safe" {
					safeB += it.PhysBytes
				} else if it.Risk == "review" || it.Risk == "backup" {
					revB += it.PhysBytes
				}
			}

			out := cmd.OutOrStdout()
			if current.EffectiveScope() == snapshot.ScopeTargeted {
				fmt.Fprintf(out, "当前快照：%s [定向扫描 · 目标：%s]（历史共 %d 份：全盘 %d 份，定向 %d 份）\n",
					current.ID, strings.Join(current.Targets, ", "), len(metas), fullCnt, targetedCnt)
			} else {
				fmt.Fprintf(out, "当前快照：%s [全盘扫描]（历史共 %d 份：全盘 %d 份，定向 %d 份）\n",
					current.ID, len(metas), fullCnt, targetedCnt)
			}
			fmt.Fprintf(out, "系统盘容量：已用 %.1f / %.1f GiB（%.1f%%），可用 %.1f GiB\n",
				float64(current.System.RootDisk.UsedBytes)/gib,
				float64(current.System.RootDisk.TotalBytes)/gib,
				current.System.RootDisk.UsedPct,
				float64(current.System.RootDisk.FreeBytes)/gib,
			)
			fmt.Fprintf(out, "评估条目：%d 项待审（安全可清 %.2f GiB · 需审/建议冷备 %.2f GiB），%d 项已忽略（%.2f GiB），%d 项膨胀唤醒\n",
				pendingCnt, float64(safeB)/gib, float64(revB)/gib, ignCnt, float64(ignB)/gib, wakeCnt)

			keepCnt, suppressCnt := countFindingsFlags(findingsDoc.Entries)
			if findingsDoc.Exists {
				updated := findingsDoc.UpdatedAt
				if updated == "" {
					updated = "未知"
				}
				fmt.Fprintf(out, "取证结论：%d 条（更新时间：%s，其中 keep %d 条，suppress_review %d 条）\n",
					len(findingsDoc.Entries), updated, keepCnt, suppressCnt)
			} else {
				fmt.Fprintf(out, "取证结论：0 条（尚未导入 findings.json）\n")
			}

			gapMinMB := uint64(200)
			if current.EffectiveScope() == snapshot.ScopeTargeted {
				gapMinMB = 10
			}
			dos := dossier.BuildDossier(current, deltas, covered, cached, 1000, gapMinMB*1024*1024, false, cfg.ScanInclude...)
			var gapGB float64
			for _, s := range dos.Suspects {
				gapGB += s.PhysGB
			}
			if len(dos.Suspects) > 0 {
				if current.EffectiveScope() == snapshot.ScopeTargeted {
					fmt.Fprintf(out, "取证缺口：%d 项未覆盖大目录/文件（>=%d MiB，合计 %.2f GiB），可运行 \"disklens dossier --snapshot %s\" 取证\n",
						len(dos.Suspects), gapMinMB, gapGB, current.ID)
				} else {
					fmt.Fprintf(out, "取证缺口：%d 项未覆盖大目录/文件（>=%d MiB，合计 %.2f GiB），可运行 \"disklens dossier\" 取证\n",
						len(dos.Suspects), gapMinMB, gapGB)
				}
			} else {
				fmt.Fprintf(out, "取证缺口：0 项未覆盖大目录/文件（>=%d MiB）\n", gapMinMB)
			}

			fmt.Fprintln(out, "\n前 12 个待审候选项：")
			shown := 0
			for _, it := range items {
				if it.Ignored && it.WakeReason == "" {
					continue
				}
				deltaStr := ""
				if it.DeltaBytes > 50*1024*1024 {
					deltaStr = fmt.Sprintf(" (+%.2fG)", float64(it.DeltaBytes)/gib)
				} else if it.DeltaBytes < -50*1024*1024 {
					deltaStr = fmt.Sprintf(" (%.2fG)", float64(it.DeltaBytes)/gib)
				}
				fmt.Fprintf(out, "  %6.2f GiB%-10s [%s|%s] %s (%s)\n",
					float64(it.PhysBytes)/gib, deltaStr, formatRiskLabel(it.Risk), formatCostLabel(it.ReDownloadCost), it.Title, it.DisplayPath)
				shown++
				if shown >= 12 {
					break
				}
			}
			_ = home
			return nil
		},
	}
	cmd.Flags().StringVar(&snapshotID, "snapshot", "", "指定要查看的历史快照 ID（默认取最新快照，不限全盘或定向）")
	return cmd
}

func newDossierCmd(home string) *cobra.Command {
	var topN int
	var minMB uint64
	var redact bool
	var outPath string
	var snapshotID string
	cmd := &cobra.Command{
		Use:   "dossier",
		Short: "导出未解释大目录的脱敏元数据取证包，供 AI Agent 分析",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(flagConfig)
			if err != nil {
				return err
			}
			var current *snapshot.Snapshot
			if strings.TrimSpace(snapshotID) != "" {
				current, err = snapshot.LoadByID(flagDataDir, strings.TrimSpace(snapshotID))
			} else {
				current, err = snapshot.LoadLatest(flagDataDir)
			}
			if err != nil {
				return err
			}
			prev, err := snapshot.LoadPreviousFor(flagDataDir, current)
			if err != nil {
				return err
			}
			effectiveMinMB := minMB
			if current.EffectiveScope() == snapshot.ScopeTargeted && !cmd.Flags().Changed("min-mb") {
				effectiveMinMB = 10
			}
			deltas := snapshot.ComputeDirDeltas(prev, current)
			userRulesDir := filepath.Join(filepath.Dir(flagConfig), "rules")
			ruleList, err := rules.LoadAll(userRulesDir)
			if err != nil {
				return err
			}
			_, covered := rules.Evaluate(current, deltas, cfg, ruleList)
			cached, err := dossier.LoadFindings(flagDataDir)
			if err != nil {
				return err
			}
			dos := dossier.BuildDossier(current, deltas, covered, cached, topN, effectiveMinMB*1024*1024, redact, cfg.ScanInclude...)
			raw, err := json.MarshalIndent(dos, "", "  ")
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if outPath != "" {
				if err := os.WriteFile(outPath, raw, 0o644); err != nil {
					return err
				}
				fmt.Fprintf(out, "已导出 %d 个待取证目录至 %s\n", len(dos.Suspects), outPath)
				return nil
			}
			fmt.Fprintln(out, string(raw))
			return nil
		},
	}
	cmd.Flags().IntVar(&topN, "top", 20, "最多导出的未解释目录数量")
	cmd.Flags().Uint64Var(&minMB, "min-mb", 200, "纳入导出的最小目录体积（MiB；定向快照默认 10 MiB）")
	cmd.Flags().BoolVar(&redact, "redact", false, "在输出路径中脱敏本机 macOS 用户名")
	cmd.Flags().StringVarP(&outPath, "out", "o", "", "将取证包 JSON 写入指定文件（默认输出到标准输出）")
	cmd.Flags().StringVar(&snapshotID, "snapshot", "", "指定要导出取证包的历史快照 ID（默认取最新快照，不限全盘或定向）")
	_ = home
	return cmd
}

func newImportFindingsCmd() *cobra.Command {
	var replace bool
	cmd := &cobra.Command{
		Use:   "import-findings <findings.json>",
		Short: "导入 AI Agent 的语义取证结论并持久化至跨快照缓存",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			entries, err := parseFindingsInput(raw)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			now := time.Now()
			if !replace {
				doc, err := loadFindingsDoc(flagDataDir)
				if err != nil {
					return fmt.Errorf("加载现有取证结论失败（拒绝覆盖）: %w", err)
				}
				combined := make([]parsedFindingEntry, 0, len(doc.Entries)+len(entries))
				combined = append(combined, doc.Entries...)
				combined = append(combined, entries...)
				merged, err := deduplicateAndStampFindings(combined, now.Format(time.RFC3339))
				if err != nil {
					return err
				}
				doc.Entries = merged
				if err := saveFindingsDoc(flagDataDir, doc, now); err != nil {
					return err
				}
				fmt.Fprintf(out, "已导入 %d 条 Agent 取证结论至 %s\n", len(entries), dossier.FindingsPath(flagDataDir))
				return nil
			}

			deduped, err := deduplicateAndStampFindings(entries, now.Format(time.RFC3339))
			if err != nil {
				return err
			}
			backupPath, err := replaceFindingsFile(flagDataDir, deduped, now)
			if err != nil {
				return err
			}
			if backupPath != "" {
				fmt.Fprintf(out, "已备份原取证结论至 %s，并以 %d 条结论原子替换 %s\n", backupPath, len(deduped), dossier.FindingsPath(flagDataDir))
			} else {
				fmt.Fprintf(out, "已以 %d 条 Agent 取证结论写入 %s\n", len(deduped), dossier.FindingsPath(flagDataDir))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&replace, "replace", false, "完整校验后备份原 findings.json 并原子替换（默认为增量合并）")
	return cmd
}

type parsedFindingEntry struct {
	Finding        dossier.Finding
	SuppressReview bool
	Raw            json.RawMessage
}

type rawFindingsDoc struct {
	Exists    bool
	UpdatedAt string
	TopFields map[string]json.RawMessage
	Entries   []parsedFindingEntry
}

type findingsListJSON struct {
	Path                string            `json:"path"`
	Exists              bool              `json:"exists"`
	UpdatedAt           string            `json:"updated_at"`
	Total               int               `json:"total"`
	KeepCount           int               `json:"keep_count"`
	SuppressReviewCount int               `json:"suppress_review_count"`
	ByRisk              map[string]int    `json:"by_risk"`
	ByCategory          map[string]int    `json:"by_category"`
	Findings            []json.RawMessage `json:"findings"`
}

func parseFindingRawEntry(raw json.RawMessage) (parsedFindingEntry, error) {
	var f dossier.Finding
	if err := json.Unmarshal(raw, &f); err != nil {
		return parsedFindingEntry{}, err
	}
	cp := make(json.RawMessage, len(raw))
	copy(cp, raw)
	return parsedFindingEntry{
		Finding:        f,
		SuppressReview: f.SuppressReview,
		Raw:            cp,
	}, nil
}

func parseFindingsInput(raw []byte) ([]parsedFindingEntry, error) {
	var rawList []json.RawMessage
	if err := json.Unmarshal(raw, &rawList); err != nil {
		var wrapper struct {
			Findings *[]json.RawMessage `json:"findings"`
		}
		if err2 := json.Unmarshal(raw, &wrapper); err2 != nil || wrapper.Findings == nil {
			return nil, fmt.Errorf("解析取证结论 JSON 失败（需为 JSON 数组或包含 \"findings\" 字段的对象）: %w", err)
		}
		rawList = *wrapper.Findings
	}
	entries := make([]parsedFindingEntry, 0, len(rawList))
	for i, itemRaw := range rawList {
		e, err := parseFindingRawEntry(itemRaw)
		if err != nil {
			return nil, fmt.Errorf("第 %d 条取证结论格式无效: %w", i+1, err)
		}
		if strings.TrimSpace(e.Finding.Path) == "" {
			return nil, fmt.Errorf("第 %d 条取证结论缺少 path 字段", i+1)
		}
		entries = append(entries, e)
	}
	return entries, nil
}

func loadFindingsDoc(dataDir string) (*rawFindingsDoc, error) {
	p := dossier.FindingsPath(dataDir)
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &rawFindingsDoc{
				Exists:    false,
				TopFields: make(map[string]json.RawMessage),
				Entries:   []parsedFindingEntry{},
			}, nil
		}
		return nil, fmt.Errorf("读取取证结论 %s 失败: %w", p, err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, fmt.Errorf("解析取证结论 %s 失败: %w", p, err)
	}
	if top == nil {
		return nil, fmt.Errorf("解析取证结论 %s 失败: 顶层对象为空", p)
	}
	var updatedAt string
	if rawUpdated, ok := top["updated_at"]; ok && string(rawUpdated) != "null" {
		if err := json.Unmarshal(rawUpdated, &updatedAt); err != nil {
			return nil, fmt.Errorf("解析取证结论 %s 的 updated_at 失败: %w", p, err)
		}
	}
	var rawList []json.RawMessage
	if rawFindings, ok := top["findings"]; ok && string(rawFindings) != "null" {
		if err := json.Unmarshal(rawFindings, &rawList); err != nil {
			return nil, fmt.Errorf("解析取证结论 %s 的 findings 数组失败: %w", p, err)
		}
	}
	entries := make([]parsedFindingEntry, 0, len(rawList))
	for i, itemRaw := range rawList {
		e, err := parseFindingRawEntry(itemRaw)
		if err != nil {
			return nil, fmt.Errorf("解析取证结论 %s 第 %d 项失败: %w", p, i+1, err)
		}
		entries = append(entries, e)
	}
	return &rawFindingsDoc{
		Exists:    true,
		UpdatedAt: updatedAt,
		TopFields: top,
		Entries:   entries,
	}, nil
}

func saveFindingsDoc(dataDir string, doc *rawFindingsDoc, now time.Time) error {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	top := make(map[string]json.RawMessage, len(doc.TopFields)+2)
	for k, v := range doc.TopFields {
		top[k] = v
	}
	updatedRaw, err := json.Marshal(now.Format(time.RFC3339))
	if err != nil {
		return err
	}
	top["updated_at"] = updatedRaw

	sorted := make([]parsedFindingEntry, len(doc.Entries))
	copy(sorted, doc.Entries)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Finding.Path < sorted[j].Finding.Path })

	rawItems := make([]json.RawMessage, 0, len(sorted))
	for _, e := range sorted {
		rawItems = append(rawItems, e.Raw)
	}
	findingsRaw, err := json.Marshal(rawItems)
	if err != nil {
		return err
	}
	top["findings"] = findingsRaw

	out, err := json.MarshalIndent(top, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(dossier.FindingsPath(dataDir), out)
}

func deduplicateAndStampFindings(entries []parsedFindingEntry, nowRFC3339 string) ([]parsedFindingEntry, error) {
	byPath := make(map[string]parsedFindingEntry, len(entries))
	for _, e := range entries {
		if e.Finding.AnalyzedAt == "" {
			var obj map[string]json.RawMessage
			if err := json.Unmarshal(e.Raw, &obj); err != nil {
				return nil, err
			}
			tsRaw, err := json.Marshal(nowRFC3339)
			if err != nil {
				return nil, err
			}
			obj["analyzed_at"] = tsRaw
			marshaled, err := json.Marshal(obj)
			if err != nil {
				return nil, err
			}
			e.Finding.AnalyzedAt = nowRFC3339
			e.Raw = marshaled
		}
		byPath[e.Finding.Path] = e
	}
	out := make([]parsedFindingEntry, 0, len(byPath))
	for _, e := range byPath {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Finding.Path < out[j].Finding.Path })
	return out, nil
}

func uniqueFindingsBackupPath(findingsPath string, now time.Time) string {
	base := fmt.Sprintf("%s.bak.%s", findingsPath, now.Format("20060102-150405"))
	if _, err := os.Stat(base); errors.Is(err, os.ErrNotExist) {
		return base
	}
	for i := 1; i < 1000; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if _, err := os.Stat(cand); errors.Is(err, os.ErrNotExist) {
			return cand
		}
	}
	return fmt.Sprintf("%s-%d", base, now.UnixNano())
}

func replaceFindingsFile(dataDir string, entries []parsedFindingEntry, now time.Time) (string, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return "", err
	}
	target := dossier.FindingsPath(dataDir)
	var backupPath string
	if existingRaw, err := os.ReadFile(target); err == nil {
		backupPath = uniqueFindingsBackupPath(target, now)
		if err := writeFileAtomic(backupPath, existingRaw); err != nil {
			return "", fmt.Errorf("备份原取证结论至 %s 失败（已中止替换）: %w", backupPath, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("读取现有取证结论 %s 失败（已中止替换）: %w", target, err)
	}

	doc := &rawFindingsDoc{
		Exists:    true,
		TopFields: make(map[string]json.RawMessage),
		Entries:   entries,
	}
	if err := saveFindingsDoc(dataDir, doc, now); err != nil {
		return backupPath, err
	}
	return backupPath, nil
}

func countFindingsFlags(entries []parsedFindingEntry) (keepCnt, suppressCnt int) {
	for _, e := range entries {
		if strings.EqualFold(strings.TrimSpace(e.Finding.RecommendedAction), "keep") {
			keepCnt++
		}
		if e.SuppressReview {
			suppressCnt++
		}
	}
	return keepCnt, suppressCnt
}

func expandHomePath(home, p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "~" {
		return home
	}
	if strings.HasPrefix(trimmed, "~/") {
		return filepath.Join(home, trimmed[2:])
	}
	return trimmed
}

func contractHomePath(home, p string) string {
	clean := filepath.Clean(p)
	cleanHome := filepath.Clean(home)
	if cleanHome != "" && (clean == cleanHome || strings.HasPrefix(clean, cleanHome+string(os.PathSeparator))) {
		return "~" + strings.TrimPrefix(clean, cleanHome)
	}
	return clean
}

func normalizeMacOSAlias(p string) string {
	p = filepath.Clean(p)
	if p == "/tmp" || strings.HasPrefix(p, "/tmp/") {
		return "/private" + p
	}
	if p == "/var" || strings.HasPrefix(p, "/var/") {
		return "/private" + p
	}
	return p
}

func normalizePathForMatch(home, p string) string {
	expanded := expandHomePath(home, p)
	if expanded == "" {
		return ""
	}
	clean := normalizeMacOSAlias(expanded)
	if clean != "/" {
		clean = strings.TrimRight(clean, string(os.PathSeparator))
	}
	return clean
}

func normalizeFindingPathForMatch(home, p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	if home != "" {
		cleanHome := filepath.Clean(home)
		if trimmed == "/Users/<user>" {
			trimmed = cleanHome
		} else if strings.HasPrefix(trimmed, "/Users/<user>/") {
			trimmed = filepath.Join(cleanHome, trimmed[len("/Users/<user>/"):])
		}
	}
	return normalizePathForMatch(home, trimmed)
}

func isAppBundleNoisePath(home, p string) bool {
	norm := normalizePathForMatch(home, p)
	if norm == "" || !strings.HasSuffix(strings.ToLower(norm), ".app") {
		return false
	}
	sysApps := "/Applications"
	userApps := normalizePathForMatch(home, filepath.Join(home, "Applications"))
	return isStrictChildOf(norm, sysApps) || (userApps != "" && isStrictChildOf(norm, userApps))
}

func isStrictChildOf(path, parent string) bool {
	if parent == "" || parent == "/" {
		return false
	}
	return strings.HasPrefix(path, parent+string(os.PathSeparator))
}

func formatCountMap(m map[string]int) string {
	if len(m) == 0 {
		return "无"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%d", k, m[k]))
	}
	return strings.Join(parts, " · ")
}

func newFindingsCmd(home string) *cobra.Command {
	findingsCmd := &cobra.Command{
		Use:   "findings",
		Short: "查看、维护与清理取证结论缓存（findings.json）",
	}

	var listJSON bool
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "列出已保存的取证结论统计摘要与明细",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			doc, err := loadFindingsDoc(flagDataDir)
			if err != nil {
				return err
			}
			keepCnt, suppressCnt := countFindingsFlags(doc.Entries)
			byRisk := make(map[string]int)
			byCategory := make(map[string]int)
			rawItems := make([]json.RawMessage, 0, len(doc.Entries))

			sorted := make([]parsedFindingEntry, len(doc.Entries))
			copy(sorted, doc.Entries)
			sort.Slice(sorted, func(i, j int) bool { return sorted[i].Finding.Path < sorted[j].Finding.Path })

			for _, e := range sorted {
				riskKey := strings.TrimSpace(e.Finding.Risk)
				if riskKey == "" {
					riskKey = "unknown"
				}
				byRisk[riskKey]++
				catKey := strings.TrimSpace(e.Finding.Category)
				if catKey == "" {
					catKey = "未分类"
				}
				byCategory[catKey]++
				rawItems = append(rawItems, e.Raw)
			}

			out := cmd.OutOrStdout()
			if listJSON {
				payload := findingsListJSON{
					Path:                dossier.FindingsPath(flagDataDir),
					Exists:              doc.Exists,
					UpdatedAt:           doc.UpdatedAt,
					Total:               len(sorted),
					KeepCount:           keepCnt,
					SuppressReviewCount: suppressCnt,
					ByRisk:              byRisk,
					ByCategory:          byCategory,
					Findings:            rawItems,
				}
				enc, err := json.MarshalIndent(payload, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(out, string(enc))
				return nil
			}

			if !doc.Exists {
				fmt.Fprintf(out, "取证结论文件尚未创建（%s，共 0 条）\n", dossier.FindingsPath(flagDataDir))
				return nil
			}
			updated := doc.UpdatedAt
			if updated == "" {
				updated = "未知"
			}
			fmt.Fprintf(out, "取证结论文件：%s\n", dossier.FindingsPath(flagDataDir))
			fmt.Fprintf(out, "总计：%d 条 · 更新时间：%s · keep：%d 条 · suppress_review：%d 条\n",
				len(sorted), updated, keepCnt, suppressCnt)
			fmt.Fprintf(out, "按风险分布：%s\n", formatCountMap(byRisk))
			fmt.Fprintf(out, "按分类分布：%s\n", formatCountMap(byCategory))
			if len(sorted) > 0 {
				fmt.Fprintln(out, "\n明细列表：")
				for _, e := range sorted {
					tags := fmt.Sprintf("[%s|%s|%s]", formatRiskLabel(e.Finding.Risk), formatActionLabel(e.Finding.RecommendedAction), e.Finding.Category)
					if e.SuppressReview {
						tags += " [suppress_review]"
					}
					fmt.Fprintf(out, "  %s %s — %s\n", tags, e.Finding.Path, e.Finding.Title)
				}
			}
			return nil
		},
	}
	listCmd.Flags().BoolVar(&listJSON, "json", false, "以 JSON 格式输出取证结论汇总与明细")

	var pruneApps bool
	removeCmd := &cobra.Command{
		Use:   "remove [路径...]",
		Short: "按规范化路径或 --prune-apps 移除取证结论并原子写回",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !pruneApps && len(args) == 0 {
				return fmt.Errorf("请至少指定一个待移除路径，或使用 --prune-apps 清理历史 App 噪音项")
			}
			doc, err := loadFindingsDoc(flagDataDir)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if !doc.Exists {
				fmt.Fprintf(out, "取证结论文件不存在（%s），未移除任何条目\n", dossier.FindingsPath(flagDataDir))
				return nil
			}
			targets := make(map[string]bool, len(args))
			for _, raw := range args {
				if norm := normalizeFindingPathForMatch(home, raw); norm != "" {
					targets[norm] = true
				}
			}
			kept := make([]parsedFindingEntry, 0, len(doc.Entries))
			removed := 0
			for _, e := range doc.Entries {
				norm := normalizeFindingPathForMatch(home, e.Finding.Path)
				if targets[norm] || (pruneApps && isAppBundleNoisePath(home, e.Finding.Path)) {
					removed++
					continue
				}
				kept = append(kept, e)
			}
			if removed == 0 {
				fmt.Fprintf(out, "未匹配到可移除的取证结论（当前保留 %d 条）\n", len(kept))
				return nil
			}
			doc.Entries = kept
			if err := saveFindingsDoc(flagDataDir, doc, time.Now()); err != nil {
				return err
			}
			fmt.Fprintf(out, "已移除 %d 条取证结论（剩余 %d 条），已原子写回 %s\n", removed, len(kept), dossier.FindingsPath(flagDataDir))
			return nil
		},
	}
	removeCmd.Flags().BoolVar(&pruneApps, "prune-apps", false, "移除历史 /Applications/*.app 与 ~/Applications/*.app 噪音项")

	findingsCmd.AddCommand(listCmd, removeCmd)
	return findingsCmd
}

func measurePhysicalBytes(targetPath string) (uint64, error) {
	fi, err := os.Lstat(targetPath)
	if err != nil {
		return 0, err
	}
	if !fi.IsDir() {
		if st, ok := fi.Sys().(*syscall.Stat_t); ok && st.Blocks > 0 {
			return uint64(st.Blocks) * 512, nil
		}
		if fi.Size() > 0 {
			return uint64(fi.Size()), nil
		}
		return 0, nil
	}
	type devIno struct {
		dev int32
		ino uint64
	}
	seen := make(map[devIno]bool)
	var total uint64
	err = filepath.WalkDir(targetPath, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrPermission) || errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return walkErr
		}
		info, err := os.Lstat(p)
		if err != nil {
			if errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			if !info.IsDir() && st.Nlink > 1 {
				key := devIno{dev: st.Dev, ino: st.Ino}
				if seen[key] {
					return nil
				}
				seen[key] = true
			}
			if st.Blocks > 0 {
				total += uint64(st.Blocks) * 512
			}
		} else if !info.IsDir() && info.Size() > 0 {
			total += uint64(info.Size())
		}
		return nil
	})
	return total, err
}

func cliPlanEntryID(absPath string) string {
	sum := sha256.Sum256([]byte(absPath))
	return "cli-" + hex.EncodeToString(sum[:6])
}

func newPlanCmd(home string) *cobra.Command {
	planCmd := &cobra.Command{
		Use:   "plan",
		Short: "管理清理计划（plan.json，仅写入计划，绝不删除文件）",
	}

	var action string
	var title string
	var note string
	var backupRoot string

	addCmd := &cobra.Command{
		Use:   "add <路径...>",
		Short: "将目标路径安全加入清理计划（强制红线校验，绝不删除文件）",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			action = strings.TrimSpace(action)
			if action != plan.ActionTrash && action != plan.ActionBackupThenTrash {
				return fmt.Errorf("无效的 --action 值 %q（仅支持 trash 或 backup_then_trash）", action)
			}

			// First validate and resolve every target path before mutating plan.json.
			type resolvedTarget struct {
				absPath     string
				displayPath string
				physBytes   uint64
			}
			seenTarget := make(map[string]bool, len(args))
			targets := make([]resolvedTarget, 0, len(args))
			for _, raw := range args {
				expanded := expandHomePath(home, raw)
				if expanded == "" {
					return fmt.Errorf("目标路径不能为空")
				}
				absPath := expanded
				if !filepath.IsAbs(absPath) {
					var err error
					absPath, err = filepath.Abs(absPath)
					if err != nil {
						return fmt.Errorf("解析路径 %q 失败: %w", raw, err)
					}
				}
				absPath = normalizeMacOSAlias(absPath)
				if err := executor.CheckRedline(home, absPath); err != nil {
					return err
				}
				if _, err := os.Lstat(absPath); err != nil {
					return fmt.Errorf("目标路径不存在或不可访问 %s: %w", raw, err)
				}
				if seenTarget[absPath] {
					continue
				}
				seenTarget[absPath] = true
				phys, err := measurePhysicalBytes(absPath)
				if err != nil {
					return fmt.Errorf("统计目标路径物理占用失败 %s: %w", absPath, err)
				}
				targets = append(targets, resolvedTarget{
					absPath:     absPath,
					displayPath: contractHomePath(home, absPath),
					physBytes:   phys,
				})
			}

			// Load existing plan.json strictly; never overwrite a corrupted plan.json.
			p, exists, err := plan.LoadPlan(flagDataDir)
			if exists && err != nil {
				return fmt.Errorf("加载现有清理计划失败（拒绝覆写）: %w", err)
			}
			if p == nil {
				p = &plan.Plan{Version: 1, Items: []plan.PlanEntry{}}
			}

			actionMode := "trash"
			if action == plan.ActionBackupThenTrash {
				actionMode = "backup_recommended"
			}

			added, updated := 0, 0
			for _, t := range targets {
				entryTitle := strings.TrimSpace(title)
				if entryTitle == "" {
					entryTitle = filepath.Base(t.absPath)
				} else if len(targets) > 1 {
					entryTitle = fmt.Sprintf("%s (%s)", entryTitle, filepath.Base(t.absPath))
				}
				if trimmedNote := strings.TrimSpace(note); trimmedNote != "" {
					entryTitle = fmt.Sprintf("%s — %s", entryTitle, trimmedNote)
				}

				matchIdx := -1
				for i, existing := range p.Items {
					cPaths := plan.ConcretePaths(existing)
					if len(cPaths) == 1 && normalizePathForMatch(home, cPaths[0]) == t.absPath {
						matchIdx = i
						break
					}
				}

				if matchIdx >= 0 {
					p.Items[matchIdx].Action = action
					p.Items[matchIdx].ActionMode = actionMode
					p.Items[matchIdx].Title = entryTitle
					p.Items[matchIdx].DisplayPath = t.displayPath
					p.Items[matchIdx].Paths = []string{t.absPath}
					p.Items[matchIdx].PhysBytes = t.physBytes
					if p.Items[matchIdx].Risk == "" {
						p.Items[matchIdx].Risk = "review"
					}
					updated++
					continue
				}

				id := cliPlanEntryID(t.absPath)
				// Ensure no ID collision with existing items.
				usedIDs := make(map[string]bool, len(p.Items))
				for _, it := range p.Items {
					usedIDs[it.ID] = true
				}
				if usedIDs[id] {
					for suffix := 2; ; suffix++ {
						cand := fmt.Sprintf("%s-%d", id, suffix)
						if !usedIDs[cand] {
							id = cand
							break
						}
					}
				}

				p.Items = append(p.Items, plan.PlanEntry{
					ID:          id,
					Source:      "cli",
					Title:       entryTitle,
					Category:    "手动计划",
					Action:      action,
					ActionMode:  actionMode,
					Risk:        "review",
					DisplayPath: t.displayPath,
					Paths:       []string{t.absPath},
					PhysBytes:   t.physBytes,
				})
				added++
			}

			if trimmedRoot := strings.TrimSpace(backupRoot); trimmedRoot != "" {
				p.BackupRoot = trimmedRoot
			}
			if strings.TrimSpace(p.BackupRoot) != "" {
				resolvedRoot, err := executor.CheckBackupRoot(home, p.BackupRoot, p)
				if err != nil {
					return err
				}
				p.BackupRoot = resolvedRoot
			}

			if err := plan.SavePlan(flagDataDir, p); err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "已写入清理计划 %s（新增 %d 项，更新 %d 项，当前计划共 %d 项）：\n",
				plan.PlanPath(flagDataDir), added, updated, len(p.Items))
			for _, t := range targets {
				fmt.Fprintf(out, "  [%s] %s（物理占用 %s）\n", formatActionLabel(action), t.displayPath, formatBytes(t.physBytes))
			}
			fmt.Fprintln(out, "下一步：请先运行 \"disklens apply\" 预演核对精确路径清单，确认后再执行 \"disklens apply --apply\"。")
			return nil
		},
	}

	addCmd.Flags().StringVar(&action, "action", plan.ActionTrash, "清理动作：trash（移入废纸篓）或 backup_then_trash（先冷备再移入废纸篓）")
	addCmd.Flags().StringVar(&title, "title", "", "计划条目标题（可选）")
	addCmd.Flags().StringVar(&note, "note", "", "计划备注说明（可选，会附加到标题中）")
	addCmd.Flags().StringVar(&backupRoot, "backup-root", "", "冷备目标目录（可选，供 backup_then_trash 使用）")

	planCmd.AddCommand(addCmd)
	return planCmd
}

func newIgnoreCmd() *cobra.Command {
	ignoreCmd := &cobra.Command{
		Use:   "ignore",
		Short: "管理审核忽略规则（仍参与扫描统计并在「已忽略」页可见，支持膨胀唤醒）",
	}

	var matchType, reason string
	var warnAbove, warnGrowth float64
	addCmd := &cobra.Command{
		Use:   "add <路径|通配符|规则ID>",
		Short: "添加或更新一条审核忽略规则",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(flagConfig)
			if err != nil {
				return err
			}
			if err := cfg.AddIgnore(config.IgnoreRule{
				Match:        args[0],
				Type:         matchType,
				Reason:       reason,
				WarnAboveGB:  warnAbove,
				WarnGrowthGB: warnGrowth,
			}); err != nil {
				return err
			}
			if err := config.Save(flagConfig, cfg); err != nil {
				return err
			}
			fmt.Printf("已将忽略规则 %q 保存至 %s\n", args[0], flagConfig)
			return nil
		},
	}
	addCmd.Flags().StringVar(&matchType, "type", "", "匹配类型：exact | glob | rule_id（省略时自动识别）")
	addCmd.Flags().StringVar(&reason, "reason", "", "可选备注，说明暂不清理该项的原因")
	addCmd.Flags().Float64Var(&warnAbove, "warn-above-gb", 0, "当体积超过 N GiB 时重新唤醒该项")
	addCmd.Flags().Float64Var(&warnGrowth, "warn-growth-gb", 0, "当较上次快照增长超过 N GiB 时重新唤醒该项")

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "列出所有审核忽略、扫描跳过与额外扫描路径规则",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(flagConfig)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "配置文件：%s\n\n审核忽略规则（%d 条）：\n", flagConfig, len(cfg.Ignore))
			sort.Slice(cfg.Ignore, func(i, j int) bool { return cfg.Ignore[i].Match < cfg.Ignore[j].Match })
			for _, r := range cfg.Ignore {
				fmt.Fprintf(out, "  [%s] %s", formatIgnoreTypeLabel(r.Type), r.Match)
				if r.Reason != "" {
					fmt.Fprintf(out, " — %s", r.Reason)
				}
				if r.WarnAboveGB > 0 || r.WarnGrowthGB > 0 {
					fmt.Fprintf(out, "（唤醒阈值：>%.1fG / +%.1fG）", r.WarnAboveGB, r.WarnGrowthGB)
				}
				fmt.Fprintln(out)
			}
			fmt.Fprintf(out, "\n扫描跳过路径（%d 条）：\n", len(cfg.ScanExclude))
			for _, p := range cfg.ScanExclude {
				fmt.Fprintf(out, "  - %s\n", p)
			}
			fmt.Fprintf(out, "\n额外扫描路径（scan_include，%d 条）：\n", len(cfg.ScanInclude))
			for _, p := range cfg.ScanInclude {
				fmt.Fprintf(out, "  - %s\n", p)
			}
			return nil
		},
	}

	rmCmd := &cobra.Command{
		Use:   "rm <匹配项>",
		Short: "移除一条审核忽略规则",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(flagConfig)
			if err != nil {
				return err
			}
			if !cfg.RemoveIgnore(args[0]) {
				return fmt.Errorf("未找到忽略规则 %q", args[0])
			}
			if err := config.Save(flagConfig, cfg); err != nil {
				return err
			}
			fmt.Printf("已移除忽略规则 %q\n", args[0])
			return nil
		},
	}

	ignoreCmd.AddCommand(addCmd, listCmd, rmCmd)
	return ignoreCmd
}

func newServeCmd(home string) *cobra.Command {
	var lan bool
	var port int
	var snapshotID string
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "启动内置 Web 审核看板（仅限只读审核与保存计划，无任何删除接口）",
		RunE: func(cmd *cobra.Command, args []string) error {
			trimmedSnapID := strings.TrimSpace(snapshotID)
			if trimmedSnapID != "" {
				if _, err := snapshot.LoadByID(flagDataDir, trimmedSnapID); err != nil {
					return err
				}
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			meta := currentBuildMeta()
			return server.ListenAndServe(ctx, server.Options{
				ConfigPath:        flagConfig,
				DataDir:           flagDataDir,
				HomeDir:           home,
				Port:              port,
				LAN:               lan,
				Version:           meta.Version,
				Commit:            meta.Commit,
				SkillSHA:          meta.SkillSHA,
				DefaultSnapshotID: trimmedSnapID,
			}, os.Stdout)
		},
	}
	cmd.Flags().BoolVar(&lan, "lan", false, "监听 0.0.0.0 并生成一次性随机令牌与终端二维码，支持局域网手机扫码审核")
	cmd.Flags().IntVar(&port, "port", 8765, "Web 服务监听的 HTTP 端口")
	cmd.Flags().StringVar(&snapshotID, "snapshot", "", "指定默认打开的历史快照 ID（全盘或定向快照均可）")
	return cmd
}

func newApplyCmd(home string) *cobra.Command {
	var apply bool
	var yes bool
	var gzip bool
	var backupRoot string

	cmd := &cobra.Command{
		Use:   "apply [plan.json]",
		Short: "预演校验（默认 dry-run）或安全执行已保存的清理计划",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(flagConfig)
			if err != nil {
				return err
			}
			var p *plan.Plan
			var planPath string
			if len(args) == 1 {
				planPath = args[0]
				raw, err := os.ReadFile(planPath)
				if err != nil {
					return err
				}
				var loaded plan.Plan
				if err := json.Unmarshal(raw, &loaded); err != nil {
					return fmt.Errorf("解析清理计划 %s 失败: %w", planPath, err)
				}
				p = &loaded
			} else {
				loaded, exists, err := plan.LoadPlan(flagDataDir)
				if err != nil {
					return err
				}
				if !exists {
					return fmt.Errorf("未在 %s 找到已保存的清理计划（请先运行 `disklens serve` 在看板中审阅并保存）", plan.PlanPath(flagDataDir))
				}
				p = loaded
				planPath = plan.PlanPath(flagDataDir)
			}

			effectiveBackupRoot := backupRoot
			if effectiveBackupRoot == "" {
				effectiveBackupRoot = p.BackupRoot
			}
			if effectiveBackupRoot == "" {
				effectiveBackupRoot = cfg.BackupRoot
			}

			opts := executor.Options{
				HomeDir:    home,
				DataDir:    flagDataDir,
				PlanPath:   planPath,
				BackupRoot: effectiveBackupRoot,
				Apply:      false,
				Gzip:       gzip,
				Out:        os.Stdout,
			}

			// Always run validation first
			rep, err := executor.Validate(p, opts)
			if err != nil {
				return err
			}

			printPlanSummary(p, rep, effectiveBackupRoot)
			if rep.HasErrors {
				return fmt.Errorf("清理计划校验未通过，请先解决以上错误再执行")
			}

			if !apply {
				fmt.Println("\n[预演模式] 未修改或移走任何文件。确认无误后请附加 `--apply` 实际执行。")
				return nil
			}

			actionable := 0
			for _, it := range p.Items {
				if it.Action != plan.ActionKeep {
					actionable++
				}
			}
			if actionable == 0 {
				fmt.Println("\n没有待执行条目（所有条目均标记为保留）。")
				return nil
			}

			if !yes {
				fi, statErr := os.Stdin.Stat()
				if statErr != nil || (fi.Mode()&os.ModeCharDevice) == 0 {
					return fmt.Errorf("使用 --apply 进行交互确认需要终端环境（或在获用户明确同意后传入 --yes）")
				}
				if !executor.ConfirmPrompt(os.Stdin, os.Stdout) {
					fmt.Println("用户已取消执行。")
					return nil
				}
			}

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			opts.Apply = true
			execRep, err := executor.Run(ctx, p, opts)
			if err != nil {
				return err
			}
			fmt.Printf("\n[完成] 已执行 %d 项清理操作", len(execRep.HistoryEntries))
			if execRep.BackupSession != "" {
				fmt.Printf(" · 冷备目录：%s", execRep.BackupSession)
			}
			fmt.Println()
			for _, iss := range execRep.Issues {
				if iss.Level == "error" {
					fmt.Fprintf(os.Stderr, "  [错误] %s：%s\n", iss.ItemID, iss.Message)
				}
			}
			if execRep.HasErrors {
				return fmt.Errorf("执行过程中有部分条目失败，请查看 history.json 与标准错误输出")
			}
			fmt.Println("已更新 history.json 并从 plan.json 移除已完成项。刷新 `disklens serve` 看板即可查看最新状态。")
			return nil
		},
	}

	cmd.Flags().BoolVar(&apply, "apply", false, "实际执行冷备归档、移入废纸篓与白名单直清命令（默认仅预演校验）")
	cmd.Flags().BoolVar(&yes, "yes", false, "跳过交互式确认提示（仅在获得明确确认后使用）")
	cmd.Flags().BoolVar(&gzip, "gzip", false, "使用 gzip 压缩冷备 tar 归档（.tar.gz）")
	cmd.Flags().StringVar(&backupRoot, "backup-root", "", "临时覆盖冷备归档的目标外置卷目录")
	return cmd
}

func printPlanSummary(p *plan.Plan, rep *executor.Report, backupRoot string) {
	var trashCnt, backupCnt, cmdCnt int
	var trashB, backupB, cmdB uint64
	for _, it := range p.Items {
		switch it.Action {
		case plan.ActionTrash:
			trashCnt++
			trashB += it.PhysBytes
		case plan.ActionBackupThenTrash:
			backupCnt++
			backupB += it.PhysBytes
		case plan.ActionCommand:
			cmdCnt++
			cmdB += it.PhysBytes
		}
	}
	fmt.Printf("清理计划摘要（共 %d 项）：\n", len(p.Items))
	fmt.Printf("  - 移至废纸篓   ：%d 项（%.2f GiB）\n", trashCnt, float64(trashB)/gib)
	fmt.Printf("  - 外置冷备后清 ：%d 项（%.2f GiB）-> %s\n", backupCnt, float64(backupB)/gib, backupRoot)
	fmt.Printf("  - 官方 CLI 直清：%d 项（%.2f GiB）[不进废纸篓]\n", cmdCnt, float64(cmdB)/gib)
	for _, it := range p.Items {
		if it.Action == plan.ActionKeep {
			continue
		}
		fmt.Printf("    * [%s] %6.2f GiB  %s (%s)\n", formatActionLabel(it.Action), float64(it.PhysBytes)/gib, it.Title, it.DisplayPath)
	}
	if len(rep.Issues) > 0 {
		fmt.Println("\n预检结果：")
		for _, iss := range rep.Issues {
			tag := "警告"
			if iss.Level == "error" {
				tag = "错误"
			}
			if iss.ItemID != "" {
				fmt.Printf("  [%s] (%s) %s\n", tag, iss.ItemID, iss.Message)
			} else {
				fmt.Printf("  [%s] %s\n", tag, iss.Message)
			}
		}
	}
}

func formatRiskLabel(risk string) string {
	switch risk {
	case "safe":
		return "安全"
	case "review":
		return "需审"
	case "backup":
		return "冷备"
	case "redline":
		return "红线"
	default:
		return risk
	}
}

func formatCostLabel(cost string) string {
	switch cost {
	case "zero":
		return "零重下"
	case "low":
		return "低重下"
	case "high":
		return "高重下"
	case "irreplaceable":
		return "不可重建"
	default:
		return cost
	}
}

func formatActionLabel(action string) string {
	switch action {
	case plan.ActionTrash:
		return "移至废纸篓"
	case plan.ActionBackupThenTrash:
		return "冷备后移至废纸篓"
	case plan.ActionCommand:
		return "官方 CLI 直清"
	case plan.ActionKeep:
		return "保留"
	default:
		return action
	}
}

func formatIgnoreTypeLabel(t string) string {
	switch t {
	case config.MatchExact:
		return "精确路径"
	case config.MatchGlob:
		return "通配规则"
	case config.MatchRuleID:
		return "规则ID"
	default:
		return t
	}
}
