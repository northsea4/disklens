package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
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
	"github.com/spf13/cobra"
)

const gib = 1024.0 * 1024.0 * 1024.0

var (
	version     = "dev"
	flagConfig  string
	flagDataDir string
)

func main() {
	home, _ := os.UserHomeDir()
	rootCmd := &cobra.Command{
		Use:     "disklens",
		Short:   "Agent-native, human-reviewed macOS disk analyzer & safe cleanup engine",
		Version: version,
	}
	rootCmd.PersistentFlags().StringVar(&flagConfig, "config", config.DefaultConfigPath(home), "Path to config.yaml")
	rootCmd.PersistentFlags().StringVar(&flagDataDir, "data-dir", config.DefaultDataDir(home), "Path to data directory")

	rootCmd.AddCommand(
		newScanCmd(home),
		newStatusCmd(home),
		newDossierCmd(home),
		newImportFindingsCmd(),
		newIgnoreCmd(),
		newServeCmd(home),
		newApplyCmd(home),
	)

	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func newScanCmd(home string) *cobra.Command {
	var minDirMB, minFileMB uint64
	var threads int
	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Run high-speed read-only APFS scan and store a compressed snapshot",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(flagConfig)
			if err != nil {
				return err
			}
			fmt.Println("Collecting macOS system context (FDA, APFS snapshots, installed apps, external volumes)...")
			sysCtx := macos.CollectContext(home)
			if !sysCtx.FDA.Granted {
				fmt.Printf("  [!] Full Disk Access NOT fully granted (denied: %v).\n", sysCtx.FDA.Denied)
				fmt.Println("      Tip: Grant your terminal Full Disk Access in System Settings -> Privacy & Security.")
			} else {
				fmt.Printf("  [OK] Full Disk Access granted · %d installed apps · %d localized Containers\n",
					len(sysCtx.InstalledApps), len(sysCtx.ContainerNames))
			}

			res, err := scanner.ScanMacOS(scanner.SystemScanOptions{
				HomeDir:      home,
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
				ID:        time.Now().Format("2006-01-02T15-04-05"),
				CreatedAt: time.Now().Format(time.RFC3339),
				System:    sysCtx,
				Scan:      *res,
			}
			outPath, err := snapshot.Save(flagDataDir, snap, cfg.MaxSnapshots)
			if err != nil {
				return err
			}
			fi, _ := os.Stat(outPath)
			fmt.Printf("\n[DONE] Scanned %d files (%.2f GiB phys) in %.1fs\n",
				res.TotalFiles, float64(res.TotalPhys)/gib, res.ElapsedMs/1000.0)
			if fi != nil {
				fmt.Printf("       Snapshot saved: %s (%.1f KiB gzipped)\n", outPath, float64(fi.Size())/1024.0)
			}
			fmt.Printf("       SSD: %.1f / %.1f GiB used (%.1f%%), %.1f GiB free\n",
				float64(sysCtx.RootDisk.UsedBytes)/gib,
				float64(sysCtx.RootDisk.TotalBytes)/gib,
				sysCtx.RootDisk.UsedPct,
				float64(sysCtx.RootDisk.FreeBytes)/gib,
			)
			for _, v := range sysCtx.ExternalVolumes {
				fmt.Printf("       External: %s (%s) — %.1f GiB free / %.1f GiB total\n",
					v.Path, v.FSType, float64(v.FreeBytes)/gib, float64(v.TotalBytes)/gib)
			}
			if len(sysCtx.APFSSnapshots) > 0 {
				fmt.Printf("       APFS local snapshots detected: %d\n", len(sysCtx.APFSSnapshots))
			}
			return nil
		},
	}
	cmd.Flags().Uint64Var(&minDirMB, "min-dir-mb", 25, "Minimum directory size (MiB) kept in snapshot")
	cmd.Flags().Uint64Var(&minFileMB, "min-file-mb", 100, "Minimum individual file size (MiB) recorded")
	cmd.Flags().IntVar(&threads, "threads", 12, "Parallel worker threads")
	return cmd
}

func newStatusCmd(home string) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show disk summary, snapshot history, and evaluated rule highlights",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(flagConfig)
			if err != nil {
				return err
			}
			latest, prev, allFiles, err := snapshot.LoadLatestTwo(flagDataDir)
			if err != nil {
				return err
			}
			deltas := snapshot.ComputeDirDeltas(prev, latest)
			userRulesDir := filepath.Join(filepath.Dir(flagConfig), "rules")
			ruleList, err := rules.LoadAll(userRulesDir)
			if err != nil {
				return err
			}
			items, _ := rules.Evaluate(latest, deltas, cfg, ruleList)
			cached, err := dossier.LoadFindings(flagDataDir)
			if err != nil {
				return err
			}
			items = dossier.MergeFindings(items, latest, deltas, cfg, cached)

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

			fmt.Printf("Latest snapshot : %s (stored snapshots: %d)\n", latest.ID, len(allFiles))
			fmt.Printf("SSD capacity    : %.1f / %.1f GiB (%.1f%% used, %.1f GiB free)\n",
				float64(latest.System.RootDisk.UsedBytes)/gib,
				float64(latest.System.RootDisk.TotalBytes)/gib,
				latest.System.RootDisk.UsedPct,
				float64(latest.System.RootDisk.FreeBytes)/gib,
			)
			fmt.Printf("Evaluated items : %d pending (Safe: %.2f GiB · Review/Backup: %.2f GiB), %d ignored (%.2f GiB), %d watchdog alerts\n",
				pendingCnt, float64(safeB)/gib, float64(revB)/gib, ignCnt, float64(ignB)/gib, wakeCnt)

			fmt.Println("\nTop 12 Pending Candidates:")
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
				fmt.Printf("  %6.2f GiB%-10s [%-7s|%-5s] %s (%s)\n",
					float64(it.PhysBytes)/gib, deltaStr, it.Risk, it.ReDownloadCost, it.Title, it.DisplayPath)
				shown++
				if shown >= 12 {
					break
				}
			}
			_ = home
			return nil
		},
	}
}

func newDossierCmd(home string) *cobra.Command {
	var topN int
	var minMB uint64
	var redact bool
	var outPath string
	cmd := &cobra.Command{
		Use:   "dossier",
		Short: "Export privacy-safe metadata dossier of unexplained large directories for AI Agents",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(flagConfig)
			if err != nil {
				return err
			}
			latest, prev, _, err := snapshot.LoadLatestTwo(flagDataDir)
			if err != nil {
				return err
			}
			deltas := snapshot.ComputeDirDeltas(prev, latest)
			userRulesDir := filepath.Join(filepath.Dir(flagConfig), "rules")
			ruleList, err := rules.LoadAll(userRulesDir)
			if err != nil {
				return err
			}
			_, covered := rules.Evaluate(latest, deltas, cfg, ruleList)
			cached, err := dossier.LoadFindings(flagDataDir)
			if err != nil {
				return err
			}
			dos := dossier.BuildDossier(latest, deltas, covered, cached, topN, minMB*1024*1024, redact)
			raw, err := json.MarshalIndent(dos, "", "  ")
			if err != nil {
				return err
			}
			if outPath != "" {
				if err := os.WriteFile(outPath, raw, 0o644); err != nil {
					return err
				}
				fmt.Printf("Wrote %d unexplained suspects to %s\n", len(dos.Suspects), outPath)
				return nil
			}
			fmt.Println(string(raw))
			return nil
		},
	}
	cmd.Flags().IntVar(&topN, "top", 20, "Maximum unexplained directories to include")
	cmd.Flags().Uint64Var(&minMB, "min-mb", 200, "Minimum directory size (MiB)")
	cmd.Flags().BoolVar(&redact, "redact", false, "Redact local macOS username in output paths")
	cmd.Flags().StringVarP(&outPath, "out", "o", "", "Write dossier JSON to file instead of stdout")
	_ = home
	return cmd
}

func newImportFindingsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "import-findings <findings.json>",
		Short: "Import Agent semantic findings JSON into persistent cross-snapshot cache",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			raw, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			var list []dossier.Finding
			if err := json.Unmarshal(raw, &list); err != nil {
				var wrapper struct {
					Findings *[]dossier.Finding `json:"findings"`
				}
				if err2 := json.Unmarshal(raw, &wrapper); err2 != nil || wrapper.Findings == nil {
					return fmt.Errorf("parse findings json: expected array or object with \"findings\" field: %w", err)
				}
				list = *wrapper.Findings
			}
			if err := dossier.SaveFindings(flagDataDir, list); err != nil {
				return err
			}
			fmt.Printf("Imported %d Agent findings into %s\n", len(list), dossier.FindingsPath(flagDataDir))
			return nil
		},
	}
}

func newIgnoreCmd() *cobra.Command {
	ignoreCmd := &cobra.Command{
		Use:   "ignore",
		Short: "Manage review ignore rules (still scanned & visible in Ignored tab with optional bloat alerts)",
	}

	var matchType, reason string
	var warnAbove, warnGrowth float64
	addCmd := &cobra.Command{
		Use:   "add <path-or-glob-or-rule-id>",
		Short: "Add or update an ignore rule",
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
			fmt.Printf("Saved ignore rule %q in %s\n", args[0], flagConfig)
			return nil
		},
	}
	addCmd.Flags().StringVar(&matchType, "type", "", "Match type: exact | glob | rule_id (auto-detected if omitted)")
	addCmd.Flags().StringVar(&reason, "reason", "", "Optional note explaining why this item is ignored")
	addCmd.Flags().Float64Var(&warnAbove, "warn-above-gb", 0, "Wake up item if size exceeds N GiB")
	addCmd.Flags().Float64Var(&warnGrowth, "warn-growth-gb", 0, "Wake up item if growth since previous snapshot exceeds N GiB")

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List all review ignore and scan-exclude rules",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(flagConfig)
			if err != nil {
				return err
			}
			fmt.Printf("Config: %s\n\nReview Ignore Rules (%d):\n", flagConfig, len(cfg.Ignore))
			sort.Slice(cfg.Ignore, func(i, j int) bool { return cfg.Ignore[i].Match < cfg.Ignore[j].Match })
			for _, r := range cfg.Ignore {
				fmt.Printf("  [%-7s] %s", r.Type, r.Match)
				if r.Reason != "" {
					fmt.Printf(" — %s", r.Reason)
				}
				if r.WarnAboveGB > 0 || r.WarnGrowthGB > 0 {
					fmt.Printf(" (wake: >%.1fG / +%.1fG)", r.WarnAboveGB, r.WarnGrowthGB)
				}
				fmt.Println()
			}
			fmt.Printf("\nScan Exclude Paths (%d):\n", len(cfg.ScanExclude))
			for _, p := range cfg.ScanExclude {
				fmt.Printf("  - %s\n", p)
			}
			return nil
		},
	}

	rmCmd := &cobra.Command{
		Use:   "rm <match>",
		Short: "Remove a review ignore rule",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(flagConfig)
			if err != nil {
				return err
			}
			if !cfg.RemoveIgnore(args[0]) {
				return fmt.Errorf("ignore rule %q not found", args[0])
			}
			if err := config.Save(flagConfig, cfg); err != nil {
				return err
			}
			fmt.Printf("Removed ignore rule %q\n", args[0])
			return nil
		},
	}

	ignoreCmd.AddCommand(addCmd, listCmd, rmCmd)
	return ignoreCmd
}

func newServeCmd(home string) *cobra.Command {
	var lan bool
	var port int
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Start embedded Web review dashboard (read & plan only; zero delete endpoints)",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return server.ListenAndServe(ctx, server.Options{
				ConfigPath: flagConfig,
				DataDir:    flagDataDir,
				HomeDir:    home,
				Port:       port,
				LAN:        lan,
			}, os.Stdout)
		},
	}
	cmd.Flags().BoolVar(&lan, "lan", false, "Listen on 0.0.0.0 with one-time random token and terminal QR code")
	cmd.Flags().IntVar(&port, "port", 8765, "HTTP port to listen on")
	return cmd
}

func newApplyCmd(home string) *cobra.Command {
	var apply bool
	var yes bool
	var gzip bool
	var backupRoot string

	cmd := &cobra.Command{
		Use:   "apply [plan.json]",
		Short: "Validate (dry-run by default) or safely execute a Cleanup Plan",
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
					return fmt.Errorf("parse plan %s: %w", planPath, err)
				}
				p = &loaded
			} else {
				loaded, exists, err := plan.LoadPlan(flagDataDir)
				if err != nil {
					return err
				}
				if !exists {
					return fmt.Errorf("no saved plan found at %s (review in `disklens serve` first)", plan.PlanPath(flagDataDir))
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
				return fmt.Errorf("plan validation failed; resolve errors above before applying")
			}

			if !apply {
				fmt.Println("\n[DRY-RUN] No files were modified or trashed. Re-run with `--apply` to execute.")
				return nil
			}

			actionable := 0
			for _, it := range p.Items {
				if it.Action != plan.ActionKeep {
					actionable++
				}
			}
			if actionable == 0 {
				fmt.Println("\nNothing to execute (all items are marked keep).")
				return nil
			}

			if !yes {
				fi, statErr := os.Stdin.Stat()
				if statErr != nil || (fi.Mode()&os.ModeCharDevice) == 0 {
					return fmt.Errorf("interactive terminal required for --apply confirmation (or pass --yes after explicit user approval)")
				}
				if !executor.ConfirmPrompt(os.Stdin, os.Stdout) {
					fmt.Println("Aborted by user.")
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
			fmt.Printf("\n[DONE] Executed %d action(s)", len(execRep.HistoryEntries))
			if execRep.BackupSession != "" {
				fmt.Printf(" · Cold backup session: %s", execRep.BackupSession)
			}
			fmt.Println()
			for _, iss := range execRep.Issues {
				if iss.Level == "error" {
					fmt.Fprintf(os.Stderr, "  [ERROR] %s: %s\n", iss.ItemID, iss.Message)
				}
			}
			if execRep.HasErrors {
				return fmt.Errorf("one or more items failed during apply; see history.json and stderr")
			}
			fmt.Println("Updated history.json and pruned completed items from plan.json. Refresh `disklens serve` to see updated tabs.")
			return nil
		},
	}

	cmd.Flags().BoolVar(&apply, "apply", false, "Actually execute cold backup, Trash moves, and whitelisted CLI commands (default is dry-run)")
	cmd.Flags().BoolVar(&yes, "yes", false, "Skip interactive confirmation prompt (use only after explicit confirmation)")
	cmd.Flags().BoolVar(&gzip, "gzip", false, "Compress cold backup tar archives with gzip (.tar.gz)")
	cmd.Flags().StringVar(&backupRoot, "backup-root", "", "Override external volume directory for Cold Backup")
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
	fmt.Printf("Plan summary (%d entries):\n", len(p.Items))
	fmt.Printf("  - Trash          : %d item(s) (%.2f GiB)\n", trashCnt, float64(trashB)/gib)
	fmt.Printf("  - Cold Backup    : %d item(s) (%.2f GiB) -> %s\n", backupCnt, float64(backupB)/gib, backupRoot)
	fmt.Printf("  - Direct CLI     : %d item(s) (%.2f GiB) [不进废纸篓]\n", cmdCnt, float64(cmdB)/gib)
	for _, it := range p.Items {
		if it.Action == plan.ActionKeep {
			continue
		}
		fmt.Printf("    * [%-17s] %6.2f GiB  %s (%s)\n", it.Action, float64(it.PhysBytes)/gib, it.Title, it.DisplayPath)
	}
	if len(rep.Issues) > 0 {
		fmt.Println("\nValidation checks:")
		for _, iss := range rep.Issues {
			tag := "WARN"
			if iss.Level == "error" {
				tag = "ERR "
			}
			if iss.ItemID != "" {
				fmt.Printf("  [%s] (%s) %s\n", tag, iss.ItemID, iss.Message)
			} else {
				fmt.Printf("  [%s] %s\n", tag, iss.Message)
			}
		}
	}
}
