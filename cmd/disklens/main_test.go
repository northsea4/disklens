package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/northsea4/disklens/internal/config"
	"github.com/northsea4/disklens/internal/dossier"
	"github.com/northsea4/disklens/internal/macos"
	"github.com/northsea4/disklens/internal/plan"
	"github.com/northsea4/disklens/internal/scanner"
	"github.com/northsea4/disklens/internal/snapshot"
)

func TestStatusFailsOnCorruptedFindingsJSON(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.yaml")
	dataDir := filepath.Join(tmp, "data")

	if err := config.Save(cfgPath, config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshot.Save(dataDir, &snapshot.Snapshot{
		ID:     "2026-12-06T12-00-00",
		System: macos.SystemContext{HomeDir: tmp},
	}, 5); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dossier.FindingsPath(dataDir), []byte("{corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}

	origCfg, origData := flagConfig, flagDataDir
	defer func() {
		flagConfig, flagDataDir = origCfg, origData
	}()
	flagConfig = cfgPath
	flagDataDir = dataDir

	cmd := newStatusCmd(tmp)
	if err := cmd.RunE(cmd, nil); err == nil {
		t.Fatalf("expected status command to return error on corrupted findings.json")
	}
}

func TestApplyCmdDryRunAndRedlineReject(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.yaml")
	dataDir := filepath.Join(tmp, "data")
	target := filepath.Join(tmp, "Library/Caches/TestItem")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(cfgPath, config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	if err := plan.SavePlan(dataDir, &plan.Plan{
		Version: 1,
		Items: []plan.PlanEntry{
			{ID: "test-item", Title: "TestItem", Action: plan.ActionTrash, DisplayPath: "~/Library/Caches/TestItem", Paths: []string{"~/Library/Caches/TestItem"}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	origCfg, origData := flagConfig, flagDataDir
	defer func() {
		flagConfig, flagDataDir = origCfg, origData
	}()
	flagConfig = cfgPath
	flagDataDir = dataDir

	// Default dry-run must succeed without deleting target
	applyCmd := newApplyCmd(tmp)
	if err := applyCmd.RunE(applyCmd, nil); err != nil {
		t.Fatalf("expected apply dry-run to succeed, got %v", err)
	}
	if _, err := os.Lstat(target); err != nil {
		t.Fatalf("dry-run must not remove target: %v", err)
	}

	// Plan targeting a redline via explicit file must fail validation
	badPlan := filepath.Join(tmp, "bad-plan.json")
	if err := os.WriteFile(badPlan, []byte(`{"version":1,"items":[{"id":"ssh","title":"SSH","action":"trash","path":"~/.ssh","paths":["~/.ssh"]}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := applyCmd.RunE(applyCmd, []string{badPlan}); err == nil {
		t.Fatalf("expected apply dry-run to reject redline ~/.ssh")
	}
}

func TestImportFindingsRejectsEmptyObjectWithoutFindingsKey(t *testing.T) {
	tmp := t.TempDir()
	badFile := filepath.Join(tmp, "empty-obj.json")
	if err := os.WriteFile(badFile, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	origData := flagDataDir
	defer func() { flagDataDir = origData }()
	flagDataDir = filepath.Join(tmp, "data")

	cmd := newImportFindingsCmd()
	if err := cmd.RunE(cmd, []string{badFile}); err == nil {
		t.Fatalf("expected import-findings to reject {} without findings key")
	}
}

func TestRootCmdChineseHelpAndVersion(t *testing.T) {
	root := newRootCmd(t.TempDir())
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"--help"})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute --help failed: %v", err)
	}
	helpText := out.String()
	for _, want := range []string{"用法:", "可用命令:", "参数:", "显示帮助信息", "显示版本号", "查看任意子命令的帮助说明"} {
		if !strings.Contains(helpText, want) {
			t.Fatalf("expected root --help output to contain %q, got:\n%s", want, helpText)
		}
	}

	out.Reset()
	rootSub := newRootCmd(t.TempDir())
	rootSub.SetOut(&out)
	rootSub.SetErr(&out)
	rootSub.SetArgs([]string{"apply", "--help"})
	if err := rootSub.Execute(); err != nil {
		t.Fatalf("execute apply --help failed: %v", err)
	}
	subText := out.String()
	for _, want := range []string{"用法:", "参数:", "全局参数:", "实际执行冷备归档"} {
		if !strings.Contains(subText, want) {
			t.Fatalf("expected apply --help output to contain %q, got:\n%s", want, subText)
		}
	}

	origVer, origCommit, origDate := version, commit, date
	defer func() {
		version, commit, date = origVer, origCommit, origDate
	}()
	version = "v0.1.0"
	commit = "abc1234"
	date = "2026-12-06T12:00:00Z"

	for _, flag := range []string{"-v", "--version"} {
		out.Reset()
		rootVer := newRootCmd(t.TempDir())
		rootVer.SetOut(&out)
		rootVer.SetErr(&out)
		rootVer.SetArgs([]string{flag})
		if err := rootVer.Execute(); err != nil {
			t.Fatalf("execute %s failed: %v", flag, err)
		}
		want := "disklens v0.1.0 (commit: abc1234, built: 2026-12-06T12:00:00Z)\n"
		if out.String() != want {
			t.Fatalf("unexpected %s output: got %q, want %q", flag, out.String(), want)
		}
	}
}

func TestResolveBuildMeta(t *testing.T) {
	// 1. Explicit ldflags take precedence over ReadBuildInfo
	bi := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.9.9"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "1234567890abcdef"},
			{Key: "vcs.time", Value: "2026-01-01T00:00:00Z"},
			{Key: "vcs.modified", Value: "true"},
		},
	}
	got := resolveBuildMeta("v0.2.0", "deadbee", "2026-12-06T10:00:00Z", bi)
	if got.Version != "v0.2.0" || got.Commit != "deadbee" || got.Date != "2026-12-06T10:00:00Z" {
		t.Fatalf("expected ldflags precedence, got %+v", got)
	}

	// 2. Fallback to ReadBuildInfo when built via go install / go build without ldflags
	got = resolveBuildMeta("dev", "none", "unknown", bi)
	if got.Version != "v0.9.9" || got.Commit != "1234567-dirty" || got.Date != "2026-01-01T00:00:00Z" {
		t.Fatalf("unexpected BuildInfo fallback: %+v", got)
	}
	if s := formatVersionString(got); s != "v0.9.9 (commit: 1234567-dirty, built: 2026-01-01T00:00:00Z)" {
		t.Fatalf("unexpected formatted string: %q", s)
	}

	// 3. Ignore Go 1.24+ local pseudo-versions / +dirty module versions so dev stays concise
	pseudoBI := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.0.0-20261206155216-d7c0376db55d+dirty"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "d7c0376db55d"},
			{Key: "vcs.modified", Value: "true"},
		},
	}
	got = resolveBuildMeta("dev", "none", "unknown", pseudoBI)
	if got.Version != "dev" || got.Commit != "d7c0376-dirty" {
		t.Fatalf("expected pseudo-version to remain dev, got %+v", got)
	}
	got = resolveBuildMeta("dev", "none", "unknown", &debug.BuildInfo{
		Main: debug.Module{Version: "v0.1.1-0.20261206155216-d7c0376db55d"},
	})
	if got.Version != "dev" {
		t.Fatalf("expected semver pseudo-version to remain dev, got %+v", got)
	}

	// 4. Minimal fallback when neither ldflags nor VCS info is present
	got = resolveBuildMeta("dev", "none", "unknown", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}})
	if s := formatVersionString(got); s != "dev" {
		t.Fatalf("expected plain dev fallback, got %q", s)
	}
}

func writeNonZeroFile(t *testing.T, path string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), size), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScanTargetedHumanJSONAndOutputNoSnapshot(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.yaml")
	dataDir := filepath.Join(tmp, "data")
	target := filepath.Join(tmp, "work")

	writeNonZeroFile(t, filepath.Join(target, "sub-big", "huge.bin"), 256*1024)
	writeNonZeroFile(t, filepath.Join(target, "sub-small", "small.bin"), 32*1024)

	if err := config.Save(cfgPath, config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}

	origCfg, origData := flagConfig, flagDataDir
	defer func() {
		flagConfig, flagDataDir = origCfg, origData
	}()

	// 1. Human-readable output + -o file (no snapshot written)
	outFile := filepath.Join(tmp, "reports", "targeted.json")
	root := newRootCmd(tmp)
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{
		"--config", cfgPath,
		"--data-dir", dataDir,
		"scan",
		"--path", target,
		"--min-dir-mb", "0",
		"--min-file-mb", "0",
		"--top", "5",
		"-o", outFile,
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("scan --path failed: %v\nstderr: %s", err, stderr.String())
	}

	// Verify snapshots/ directory was NEVER created
	if _, err := os.Stat(filepath.Join(dataDir, "snapshots")); !os.IsNotExist(err) {
		t.Fatalf("targeted scan must not create snapshots directory, got err=%v", err)
	}

	text := stdout.String()
	for _, want := range []string{"定向扫描完成", "扫描目标", "总物理占用", "Top 5 最大子目录", "Top 5 最大单文件", "sub-big", "huge.bin", outFile} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected human output to contain %q, got:\n%s", want, text)
		}
	}

	// Verify -o output file is valid JSON
	rawFile, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("failed to read -o file: %v", err)
	}
	var fileRep targetedScanReport
	if err := json.Unmarshal(rawFile, &fileRep); err != nil {
		t.Fatalf("invalid JSON in -o file: %v\n%s", err, string(rawFile))
	}
	if fileRep.TotalFiles < 2 || len(fileRep.TopDirs) == 0 || len(fileRep.TopFiles) == 0 {
		t.Fatalf("unexpected targeted report from -o: %+v", fileRep)
	}
	if !strings.HasSuffix(fileRep.TopFiles[0].Path, "huge.bin") {
		t.Fatalf("expected huge.bin to be top file, got %+v", fileRep.TopFiles)
	}

	// 2. Pure --json stdout output (no noise text)
	stdout.Reset()
	stderr.Reset()
	rootJSON := newRootCmd(tmp)
	rootJSON.SetOut(&stdout)
	rootJSON.SetErr(&stderr)
	rootJSON.SetArgs([]string{
		"--config", cfgPath,
		"--data-dir", dataDir,
		"scan",
		"--path", target,
		"--min-dir-mb", "0",
		"--min-file-mb", "0",
		"--top", "1",
		"--json",
	})
	if err := rootJSON.Execute(); err != nil {
		t.Fatalf("scan --path --json failed: %v", err)
	}
	var jsonRep targetedScanReport
	if err := json.Unmarshal(stdout.Bytes(), &jsonRep); err != nil {
		t.Fatalf("stdout with --json must be pure valid JSON, got error %v:\n%s", err, stdout.String())
	}
	if len(jsonRep.TopDirs) != 1 || len(jsonRep.TopFiles) != 1 {
		t.Fatalf("expected --top 1 to truncate dirs/files to 1, got dirs=%d files=%d", len(jsonRep.TopDirs), len(jsonRep.TopFiles))
	}
	if _, err := os.Stat(filepath.Join(dataDir, "snapshots")); !os.IsNotExist(err) {
		t.Fatalf("targeted --json scan must not create snapshots directory")
	}
}

func TestScanTargetedMultiPathCommaSymlinkAndParentChildPruning(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.yaml")
	dataDir := filepath.Join(tmp, "data")

	parentDir := filepath.Join(tmp, "parent")
	childDir := filepath.Join(parentDir, "child")
	commaDir := filepath.Join(tmp, "dir,with,comma")
	symlinkDir := filepath.Join(tmp, "parent-link")

	writeNonZeroFile(t, filepath.Join(childDir, "a.bin"), 64*1024)
	writeNonZeroFile(t, filepath.Join(commaDir, "b.bin"), 64*1024)
	if err := os.Symlink(parentDir, symlinkDir); err != nil {
		t.Fatal(err)
	}

	if err := config.Save(cfgPath, config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}

	origCfg, origData := flagConfig, flagDataDir
	defer func() {
		flagConfig, flagDataDir = origCfg, origData
	}()

	root := newRootCmd(tmp)
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{
		"--config", cfgPath,
		"--data-dir", dataDir,
		"scan",
		"--path", parentDir,
		"--path", childDir,
		"--path", symlinkDir,
		"--path", commaDir,
		"--min-dir-mb", "0",
		"--min-file-mb", "0",
		"--json",
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("multi-path targeted scan failed: %v\nstderr: %s", err, stderr.String())
	}

	var rep targetedScanReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, stdout.String())
	}
	if len(rep.Targets) != 2 {
		t.Fatalf("expected 2 deduplicated/pruned targets (parent + commaDir), got %d: %v", len(rep.Targets), rep.Targets)
	}
	if rep.TotalFiles != 2 {
		t.Fatalf("expected exactly 2 files without double-counting child/symlink, got %d", rep.TotalFiles)
	}
}

func TestScanTargetedExplicitTargetOverridesScanExclude(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.yaml")
	dataDir := filepath.Join(tmp, "data")

	target := filepath.Join(tmp, "excluded-root")
	keptFile := filepath.Join(target, "kept.bin")
	excludedSub := filepath.Join(target, "skip-me")
	skippedFile := filepath.Join(excludedSub, "skip.bin")

	writeNonZeroFile(t, keptFile, 128*1024)
	writeNonZeroFile(t, skippedFile, 128*1024)

	cfg := config.DefaultConfig()
	cfg.ScanExclude = []string{target, excludedSub}
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	origCfg, origData := flagConfig, flagDataDir
	defer func() {
		flagConfig, flagDataDir = origCfg, origData
	}()

	root := newRootCmd(tmp)
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{
		"--config", cfgPath,
		"--data-dir", dataDir,
		"scan",
		"--path", target,
		"--min-dir-mb", "0",
		"--min-file-mb", "0",
		"--json",
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("targeted scan with scan_exclude failed: %v", err)
	}

	var rep targetedScanReport
	if err := json.Unmarshal(stdout.Bytes(), &rep); err != nil {
		t.Fatalf("invalid JSON output: %v\n%s", err, stdout.String())
	}
	if rep.TotalFiles != 1 {
		t.Fatalf("expected explicit target to be scanned (1 file) while excluded subdir is skipped, got TotalFiles=%d, files=%+v", rep.TotalFiles, rep.TopFiles)
	}
	if len(rep.TopFiles) != 1 || !strings.HasSuffix(rep.TopFiles[0].Path, "kept.bin") {
		t.Fatalf("expected only kept.bin to be reported, got %+v", rep.TopFiles)
	}
}

func TestScanFlagValidation(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.yaml")
	if err := config.Save(cfgPath, config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}

	origCfg, origData := flagConfig, flagDataDir
	defer func() {
		flagConfig, flagDataDir = origCfg, origData
	}()

	cases := [][]string{
		{"--config", cfgPath, "scan", "--json"},
		{"--config", cfgPath, "scan", "-o", filepath.Join(tmp, "out.json")},
		{"--config", cfgPath, "scan", "--output", filepath.Join(tmp, "out.json")},
		{"--config", cfgPath, "scan", "--path", tmp, "--top", "0"},
		{"--config", cfgPath, "scan", "--path", tmp, "--top", "-3"},
	}
	for _, args := range cases {
		root := newRootCmd(tmp)
		var out bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(args)
		if err := root.Execute(); err == nil {
			t.Fatalf("expected error for args %v, got nil", args)
		}
	}
}

func TestIgnoreListDisplaysScanInclude(t *testing.T) {
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.yaml")
	cfg := config.DefaultConfig()
	cfg.ScanInclude = []string{"/opt/custom-data", "~/Workspace/archive"}
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	origCfg := flagConfig
	defer func() { flagConfig = origCfg }()

	root := newRootCmd(tmp)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"--config", cfgPath, "ignore", "list"})
	if err := root.Execute(); err != nil {
		t.Fatalf("ignore list failed: %v", err)
	}
	text := out.String()
	for _, want := range []string{"额外扫描路径", "scan_include", "/opt/custom-data", "~/Workspace/archive"} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected ignore list output to contain %q, got:\n%s", want, text)
		}
	}
}

func TestImportFindingsSingleFilePath(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	findingsFile := filepath.Join(tmp, "single-file-finding.json")
	payload := `[
  {
    "path": "~/Downloads/ubuntu-24.04.iso",
    "title": "Ubuntu 安装镜像",
    "owner_app": "Browser",
    "category": "下载安装包",
    "risk": "safe",
    "re_download_cost": "low",
    "action_mode": "trash",
    "recommended_action": "trash",
    "explain": "可重新下载的操作系统 ISO 镜像单文件"
  }
]`
	if err := os.WriteFile(findingsFile, []byte(payload), 0o644); err != nil {
		t.Fatal(err)
	}

	origData := flagDataDir
	defer func() { flagDataDir = origData }()
	flagDataDir = dataDir

	cmd := newImportFindingsCmd()
	if err := cmd.RunE(cmd, []string{findingsFile}); err != nil {
		t.Fatalf("import-findings failed on single file path: %v", err)
	}
	loaded, err := dossier.LoadFindings(dataDir)
	if err != nil {
		t.Fatalf("LoadFindings failed: %v", err)
	}
	if _, ok := loaded["~/Downloads/ubuntu-24.04.iso"]; !ok {
		t.Fatalf("expected single file finding to be saved, got keys: %v", loaded)
	}
}

func TestDossierCmdIncludesCustomScanIncludeRoots(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	cfgPath := filepath.Join(tmp, "config.yaml")
	dataDir := filepath.Join(tmp, "data")
	customRoot := filepath.Join(tmp, "custom-volume")
	customSubDir := filepath.Join(customRoot, "big-dataset")
	customBigFile := filepath.Join(customRoot, "archive.tar")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(customSubDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := config.DefaultConfig()
	cfg.ScanInclude = []string{customRoot}
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	const mb = uint64(1024 * 1024)
	if _, err := snapshot.Save(dataDir, &snapshot.Snapshot{
		ID:     "2026-12-11T00-00-00",
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: customRoot, Phys: 800 * mb, Files: 10},
				{Path: customSubDir, Phys: 500 * mb, Files: 9},
			},
			LargeFiles: []scanner.FileEntry{
				{Path: customBigFile, Phys: 300 * mb},
			},
		},
	}, 5); err != nil {
		t.Fatal(err)
	}

	origCfg, origData := flagConfig, flagDataDir
	defer func() {
		flagConfig, flagDataDir = origCfg, origData
	}()

	outFile := filepath.Join(tmp, "dossier.json")
	root := newRootCmd(home)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{
		"--config", cfgPath,
		"--data-dir", dataDir,
		"dossier",
		"--min-mb", "200",
		"-o", outFile,
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("dossier command failed: %v", err)
	}

	raw, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read dossier output failed: %v", err)
	}
	var dos dossier.Dossier
	if err := json.Unmarshal(raw, &dos); err != nil {
		t.Fatalf("unmarshal dossier JSON failed: %v\n%s", err, string(raw))
	}

	foundDir, foundFile := false, false
	for _, s := range dos.Suspects {
		if s.Path == customRoot {
			t.Fatalf("custom scan_include root itself must be skipped in dossier, got %+v", s)
		}
		if s.Path == customSubDir && s.EntryType == "dir" {
			foundDir = true
		}
		if s.Path == customBigFile && s.EntryType == "file" {
			foundFile = true
		}
	}
	if !foundDir || !foundFile {
		t.Fatalf("expected dossier to include custom scan_include child dir and big file, got suspects: %+v", dos.Suspects)
	}
}
