package main

import (
	"bytes"
	"encoding/json"
	"fmt"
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
	"github.com/northsea4/disklens/skills"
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
		want := fmt.Sprintf("disklens v0.1.0 (commit: abc1234, built: 2026-12-06T12:00:00Z, skill: %s)\n", skills.ShortSHA256())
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

	// 5. SkillSHA appended to formatted version string (both full and minimal dev)
	withSkill := buildMeta{
		Version:  "v0.9.9",
		Commit:   "1234567",
		Date:     "2026-01-01T00:00:00Z",
		SkillSHA: "deadbeef",
	}
	if s := formatVersionString(withSkill); s != "v0.9.9 (commit: 1234567, built: 2026-01-01T00:00:00Z, skill: deadbeef)" {
		t.Fatalf("unexpected formatted string with SkillSHA: %q", s)
	}
	devWithSkill := buildMeta{
		Version:  "dev",
		Commit:   "none",
		Date:     "unknown",
		SkillSHA: "deadbeef",
	}
	if s := formatVersionString(devWithSkill); s != "dev (skill: deadbeef)" {
		t.Fatalf("unexpected dev formatted string with SkillSHA: %q", s)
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

func TestScanTargetedHumanJSONAndOutputSaveAndNoSave(t *testing.T) {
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

	// 1. --no-save skips creating snapshots/
	rootNoSave := newRootCmd(tmp)
	var stdout, stderr bytes.Buffer
	rootNoSave.SetOut(&stdout)
	rootNoSave.SetErr(&stderr)
	rootNoSave.SetArgs([]string{
		"--config", cfgPath,
		"--data-dir", dataDir,
		"scan",
		"--path", target,
		"--no-save",
		"--min-dir-mb", "0",
		"--min-file-mb", "0",
		"--top", "5",
	})
	if err := rootNoSave.Execute(); err != nil {
		t.Fatalf("scan --path --no-save failed: %v\nstderr: %s", err, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(dataDir, "snapshots")); !os.IsNotExist(err) {
		t.Fatalf("targeted scan with --no-save must not create snapshots directory, got err=%v", err)
	}

	// 2. Default scan --path saves targeted snapshot + human output + -o JSON with snapshot_id
	stdout.Reset()
	stderr.Reset()
	outFile := filepath.Join(tmp, "reports", "targeted.json")
	root := newRootCmd(tmp)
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

	text := stdout.String()
	for _, want := range []string{"定向扫描完成", "定向快照已保存", "disklens dossier --snapshot", "disklens serve --snapshot", "扫描目标", "总物理占用", "Top 5 最大子目录", "Top 5 最大单文件", "sub-big", "huge.bin", outFile} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected human output to contain %q, got:\n%s", want, text)
		}
	}

	// Verify -o output file is valid JSON with snapshot_id
	rawFile, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("failed to read -o file: %v", err)
	}
	var fileRep targetedScanReport
	if err := json.Unmarshal(rawFile, &fileRep); err != nil {
		t.Fatalf("invalid JSON in -o file: %v\n%s", err, string(rawFile))
	}
	if fileRep.SnapshotID == "" {
		t.Fatalf("expected snapshot_id in saved targeted report")
	}
	if fileRep.TotalFiles < 2 || len(fileRep.TopDirs) == 0 || len(fileRep.TopFiles) == 0 {
		t.Fatalf("unexpected targeted report from -o: %+v", fileRep)
	}
	if !strings.HasSuffix(fileRep.TopFiles[0].Path, "huge.bin") {
		t.Fatalf("expected huge.bin to be top file, got %+v", fileRep.TopFiles)
	}
	savedSnap, err := snapshot.LoadByID(dataDir, fileRep.SnapshotID)
	if err != nil || savedSnap.EffectiveScope() != snapshot.ScopeTargeted {
		t.Fatalf("expected saved targeted snapshot %q, got snap=%v err=%v", fileRep.SnapshotID, savedSnap, err)
	}

	// 3. Pure --json stdout output (with --no-save omits snapshot_id)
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
		"--no-save",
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
	if jsonRep.SnapshotID != "" {
		t.Fatalf("expected empty snapshot_id with --no-save, got %q", jsonRep.SnapshotID)
	}
	if len(jsonRep.TopDirs) != 1 || len(jsonRep.TopFiles) != 1 {
		t.Fatalf("expected --top 1 to truncate dirs/files to 1, got dirs=%d files=%d", len(jsonRep.TopDirs), len(jsonRep.TopFiles))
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

func TestFindingsListAndRemovePreservesUnknownFields(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}

	seedJSON := `{
  "updated_at": "2026-12-11T10:00:00Z",
  "custom_meta": "keep-me",
  "findings": [
    {
      "path": "/Applications/SampleApp.app",
      "title": "SampleApp",
      "category": "应用程序",
      "risk": "review",
      "re_download_cost": "low",
      "action_mode": "trash",
      "recommended_action": "keep",
      "explain": "已安装应用"
    },
    {
      "path": "~/Applications/LocalTool.app",
      "title": "LocalTool",
      "category": "应用程序",
      "risk": "review",
      "re_download_cost": "low",
      "action_mode": "trash",
      "recommended_action": "keep",
      "explain": "用户目录应用"
    },
    {
      "path": "~/Library/Caches/SampleCache",
      "title": "SampleCache",
      "category": "缓存",
      "risk": "safe",
      "re_download_cost": "zero",
      "action_mode": "trash",
      "recommended_action": "trash",
      "explain": "可重建缓存",
      "custom_extra": 42
    },
    {
      "path": "~/Library/Application Support/VendorTool",
      "title": "VendorTool",
      "category": "用户数据",
      "risk": "review",
      "re_download_cost": "high",
      "action_mode": "backup_recommended",
      "recommended_action": "keep",
      "explain": "核心工具数据",
      "suppress_review": true
    }
  ]
}`
	if err := os.WriteFile(dossier.FindingsPath(dataDir), []byte(seedJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	origData := flagDataDir
	defer func() { flagDataDir = origData }()

	// 1. findings list --json
	root := newRootCmd(home)
	var jsonOut bytes.Buffer
	root.SetOut(&jsonOut)
	root.SetErr(&jsonOut)
	root.SetArgs([]string{"--data-dir", dataDir, "findings", "list", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("findings list --json failed: %v", err)
	}
	var listRes findingsListJSON
	if err := json.Unmarshal(jsonOut.Bytes(), &listRes); err != nil {
		t.Fatalf("unmarshal findings list json failed: %v\n%s", err, jsonOut.String())
	}
	if listRes.Total != 4 || listRes.KeepCount != 3 || listRes.SuppressReviewCount != 1 {
		t.Fatalf("unexpected findings list counts: %+v", listRes)
	}
	if listRes.UpdatedAt != "2026-12-11T10:00:00Z" || listRes.ByRisk["safe"] != 1 || listRes.ByRisk["review"] != 3 {
		t.Fatalf("unexpected findings list metadata/risk: %+v", listRes)
	}

	// 2. findings list (human)
	root = newRootCmd(home)
	var textOut bytes.Buffer
	root.SetOut(&textOut)
	root.SetErr(&textOut)
	root.SetArgs([]string{"--data-dir", dataDir, "findings", "list"})
	if err := root.Execute(); err != nil {
		t.Fatalf("findings list failed: %v", err)
	}
	if !strings.Contains(textOut.String(), "总计：4 条") || !strings.Contains(textOut.String(), "[suppress_review]") {
		t.Fatalf("unexpected human findings list output:\n%s", textOut.String())
	}

	// 3. findings remove --prune-apps
	root = newRootCmd(home)
	var pruneOut bytes.Buffer
	root.SetOut(&pruneOut)
	root.SetErr(&pruneOut)
	root.SetArgs([]string{"--data-dir", dataDir, "findings", "remove", "--prune-apps"})
	if err := root.Execute(); err != nil {
		t.Fatalf("findings remove --prune-apps failed: %v", err)
	}
	if !strings.Contains(pruneOut.String(), "已移除 2 条") {
		t.Fatalf("expected 2 removed app entries, got:\n%s", pruneOut.String())
	}

	// Verify unknown top-level and per-entry fields preserved
	afterRaw, err := os.ReadFile(dossier.FindingsPath(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(afterRaw), `"custom_meta": "keep-me"`) {
		t.Fatalf("expected unknown top-level field custom_meta preserved, got:\n%s", string(afterRaw))
	}
	if !strings.Contains(string(afterRaw), `"custom_extra": 42`) || !strings.Contains(string(afterRaw), `"suppress_review": true`) {
		t.Fatalf("expected unknown entry fields preserved, got:\n%s", string(afterRaw))
	}

	// 4. findings remove by normalized absolute path (matching ~/... entry)
	absCache := filepath.Join(home, "Library/Caches/SampleCache")
	root = newRootCmd(home)
	var rmOut bytes.Buffer
	root.SetOut(&rmOut)
	root.SetErr(&rmOut)
	root.SetArgs([]string{"--data-dir", dataDir, "findings", "remove", absCache})
	if err := root.Execute(); err != nil {
		t.Fatalf("findings remove path failed: %v", err)
	}
	if !strings.Contains(rmOut.String(), "已移除 1 条") {
		t.Fatalf("expected 1 removed entry, got:\n%s", rmOut.String())
	}

	// 5. Corrupted findings.json must abort without overwriting
	corruptContent := "{broken-json"
	if err := os.WriteFile(dossier.FindingsPath(dataDir), []byte(corruptContent), 0o644); err != nil {
		t.Fatal(err)
	}
	root = newRootCmd(home)
	root.SetArgs([]string{"--data-dir", dataDir, "findings", "remove", "--prune-apps"})
	if err := root.Execute(); err == nil {
		t.Fatalf("expected findings remove to fail on corrupted findings.json")
	}
	gotCorrupt, _ := os.ReadFile(dossier.FindingsPath(dataDir))
	if string(gotCorrupt) != corruptContent {
		t.Fatalf("corrupted findings.json must not be overwritten")
	}
}

func TestImportFindingsReplaceBacksUpAndValidates(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}

	original := `{"updated_at":"2026-12-01T00:00:00Z","findings":[{"path":"~/old","title":"Old","category":"其他","risk":"review","re_download_cost":"low","action_mode":"trash","recommended_action":"keep","explain":"old"}]}`
	if err := os.WriteFile(dossier.FindingsPath(dataDir), []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	origData := flagDataDir
	defer func() { flagDataDir = origData }()

	// Invalid input must fail BEFORE backing up or modifying existing findings.json
	badFile := filepath.Join(tmp, "bad.json")
	if err := os.WriteFile(badFile, []byte(`[{"title":"missing-path"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	root := newRootCmd(home)
	root.SetArgs([]string{"--data-dir", dataDir, "import-findings", "--replace", badFile})
	if err := root.Execute(); err == nil {
		t.Fatalf("expected import-findings --replace to reject entry missing path")
	}
	stillOrig, _ := os.ReadFile(dossier.FindingsPath(dataDir))
	if string(stillOrig) != original {
		t.Fatalf("original findings.json must remain untouched on invalid input")
	}
	baks, _ := filepath.Glob(filepath.Join(dataDir, "findings.json.bak.*"))
	if len(baks) != 0 {
		t.Fatalf("expected no backup file on validation failure, got %v", baks)
	}

	// Valid input backs up old findings.json and atomically replaces it
	goodFile := filepath.Join(tmp, "good.json")
	if err := os.WriteFile(goodFile, []byte(`[
		{"path":"~/Library/Caches/NewOne","title":"NewOne","category":"缓存","risk":"safe","re_download_cost":"zero","action_mode":"trash","recommended_action":"trash","explain":"new","suppress_review":true}
	]`), 0o644); err != nil {
		t.Fatal(err)
	}
	root = newRootCmd(home)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"--data-dir", dataDir, "import-findings", "--replace", goodFile})
	if err := root.Execute(); err != nil {
		t.Fatalf("import-findings --replace failed: %v", err)
	}

	baks, _ = filepath.Glob(filepath.Join(dataDir, "findings.json.bak.*"))
	if len(baks) != 1 {
		t.Fatalf("expected 1 backup file, got %v", baks)
	}
	bakBytes, err := os.ReadFile(baks[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(bakBytes) != original {
		t.Fatalf("backup content mismatch: got %s", string(bakBytes))
	}

	doc, err := loadFindingsDoc(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Entries) != 1 || doc.Entries[0].Finding.Path != "~/Library/Caches/NewOne" || !doc.Entries[0].SuppressReview {
		t.Fatalf("unexpected replaced findings doc: %+v", doc.Entries)
	}
}

func TestPlanAddMergeRedlineAndCorruptedGuard(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	targetDir := filepath.Join(home, "Library/Caches/TestPkg")
	backupDir := filepath.Join(tmp, "cold-backups")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeNonZeroFile(t, filepath.Join(targetDir, "payload.bin"), 64*1024)

	// Seed an existing plan item that MUST be preserved
	if err := plan.SavePlan(dataDir, &plan.Plan{
		Version: 1,
		Items: []plan.PlanEntry{
			{
				ID:          "existing-item",
				Title:       "Existing",
				Action:      plan.ActionTrash,
				DisplayPath: "~/Library/Caches/OldPkg",
				Paths:       []string{filepath.Join(home, "Library/Caches/OldPkg")},
				PhysBytes:   4096,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	origData := flagDataDir
	defer func() { flagDataDir = origData }()

	// 1. Add target via ~ path
	root := newRootCmd(home)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{
		"--data-dir", dataDir,
		"plan", "add", "~/Library/Caches/TestPkg",
		"--action", "trash",
		"--title", "测试缓存包",
		"--note", "可重建",
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("plan add failed: %v", err)
	}
	if !strings.Contains(out.String(), "disklens apply") {
		t.Fatalf("expected apply dry-run hint in output:\n%s", out.String())
	}
	if _, err := os.Lstat(targetDir); err != nil {
		t.Fatalf("plan add must never delete target directory: %v", err)
	}

	p, exists, err := plan.LoadPlan(dataDir)
	if err != nil || !exists {
		t.Fatalf("load plan failed: exists=%v err=%v", exists, err)
	}
	if len(p.Items) != 2 {
		t.Fatalf("expected 2 items (existing + new), got %d: %+v", len(p.Items), p.Items)
	}
	if p.Items[0].ID != "existing-item" {
		t.Fatalf("existing plan item was not preserved: %+v", p.Items)
	}
	if p.Items[1].PhysBytes == 0 || p.Items[1].Action != plan.ActionTrash || !strings.Contains(p.Items[1].Title, "测试缓存包") || !strings.Contains(p.Items[1].Title, "可重建") {
		t.Fatalf("unexpected added plan item: %+v", p.Items[1])
	}

	// 2. Idempotent update on same path with backup_then_trash + --backup-root
	root = newRootCmd(home)
	out.Reset()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{
		"--data-dir", dataDir,
		"plan", "add", targetDir,
		"--action", "backup_then_trash",
		"--backup-root", backupDir,
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("plan add idempotent update failed: %v", err)
	}
	p, _, err = plan.LoadPlan(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 2 {
		t.Fatalf("expected idempotent update to keep 2 items, got %d", len(p.Items))
	}
	if p.Items[1].Action != plan.ActionBackupThenTrash || p.BackupRoot != backupDir {
		t.Fatalf("expected updated action and backup_root, got item=%+v backup_root=%q", p.Items[1], p.BackupRoot)
	}

	// 3. Redline path (~/.ssh) must be rejected
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	root = newRootCmd(home)
	root.SetArgs([]string{"--data-dir", dataDir, "plan", "add", "~/.ssh"})
	if err := root.Execute(); err == nil {
		t.Fatalf("expected plan add to reject redline ~/.ssh")
	}

	// 4. Nonexistent path must be rejected
	root = newRootCmd(home)
	root.SetArgs([]string{"--data-dir", dataDir, "plan", "add", "~/Library/Caches/DoesNotExist"})
	if err := root.Execute(); err == nil {
		t.Fatalf("expected plan add to reject nonexistent path")
	}

	// 5. Corrupted plan.json must abort without overwriting
	corruptPlan := "{corrupt-plan"
	if err := os.WriteFile(plan.PlanPath(dataDir), []byte(corruptPlan), 0o644); err != nil {
		t.Fatal(err)
	}
	root = newRootCmd(home)
	root.SetArgs([]string{"--data-dir", dataDir, "plan", "add", targetDir})
	if err := root.Execute(); err == nil {
		t.Fatalf("expected plan add to fail on corrupted plan.json")
	}
	gotCorrupt, _ := os.ReadFile(plan.PlanPath(dataDir))
	if string(gotCorrupt) != corruptPlan {
		t.Fatalf("corrupted plan.json must not be overwritten")
	}
}

func TestStatusShowsFindingsSummaryAndDossierGap(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgPath := filepath.Join(tmp, "config.yaml")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(cfgPath, config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}

	const mb = uint64(1024 * 1024)
	uncoveredDir := filepath.Join(home, "CustomData/UncoveredDataset")
	if _, err := snapshot.Save(dataDir, &snapshot.Snapshot{
		ID:     "2026-12-11T12-00-00",
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: filepath.Join(home, "CustomData"), Phys: 500 * mb, Files: 20},
				{Path: uncoveredDir, Phys: 500 * mb, Files: 20},
			},
		},
	}, 5); err != nil {
		t.Fatal(err)
	}

	findingsJSON := `{
  "updated_at": "2026-12-11T11:30:00Z",
  "findings": [
    {
      "path": "~/Library/Caches/CoveredOne",
      "title": "CoveredOne",
      "category": "缓存",
      "risk": "safe",
      "re_download_cost": "zero",
      "action_mode": "trash",
      "recommended_action": "trash",
      "explain": "cache"
    },
    {
      "path": "~/Library/Application Support/KnownKeep",
      "title": "KnownKeep",
      "category": "用户数据",
      "risk": "review",
      "re_download_cost": "high",
      "action_mode": "backup_recommended",
      "recommended_action": "keep",
      "explain": "keep",
      "suppress_review": true
    }
  ]
}`
	if err := os.WriteFile(dossier.FindingsPath(dataDir), []byte(findingsJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	origCfg, origData := flagConfig, flagDataDir
	defer func() {
		flagConfig, flagDataDir = origCfg, origData
	}()

	root := newRootCmd(home)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"--config", cfgPath, "--data-dir", dataDir, "status"})
	if err := root.Execute(); err != nil {
		t.Fatalf("status command failed: %v", err)
	}
	text := out.String()
	for _, want := range []string{
		"取证结论：2 条（更新时间：2026-12-11T11:30:00Z，其中 keep 1 条，suppress_review 1 条）",
		"取证缺口：1 项未覆盖大目录/文件（>=200 MiB",
		"disklens dossier",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected status output to contain %q, got:\n%s", want, text)
		}
	}
}

func TestFindingsRemoveAndPlanAddMacOSAliasAndRedactedUser(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. findings remove: /tmp/... matches /private/tmp/... and /Users/<user>/... matches ~/...
	seed := `{
  "updated_at": "2026-12-11T10:00:00Z",
  "findings": [
    {
      "path": "/private/tmp/disklens-alias-entry",
      "title": "TmpEntry",
      "category": "缓存",
      "risk": "safe",
      "re_download_cost": "zero",
      "action_mode": "trash",
      "recommended_action": "trash",
      "explain": "tmp"
    },
    {
      "path": "/Users/<user>/Library/Caches/RedactedCache",
      "title": "RedactedCache",
      "category": "缓存",
      "risk": "safe",
      "re_download_cost": "zero",
      "action_mode": "trash",
      "recommended_action": "trash",
      "explain": "redacted"
    },
    {
      "path": "~/Library/Caches/KeepMe",
      "title": "KeepMe",
      "category": "缓存",
      "risk": "safe",
      "re_download_cost": "zero",
      "action_mode": "trash",
      "recommended_action": "keep",
      "explain": "keep"
    }
  ]
}`
	if err := os.WriteFile(dossier.FindingsPath(dataDir), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	origData := flagDataDir
	defer func() { flagDataDir = origData }()

	root := newRootCmd(home)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{
		"--data-dir", dataDir,
		"findings", "remove",
		"/tmp/disklens-alias-entry",
		"~/Library/Caches/RedactedCache",
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("findings remove alias failed: %v", err)
	}
	doc, err := loadFindingsDoc(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Entries) != 1 || doc.Entries[0].Finding.Path != "~/Library/Caches/KeepMe" {
		t.Fatalf("expected only KeepMe remaining, got: %+v", doc.Entries)
	}

	// 2. plan add: /tmp/<dir> idempotently updates existing /private/tmp/<dir> without duplicating
	aliasDir, err := os.MkdirTemp("/tmp", "disklens-plan-alias-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(aliasDir) })
	writeNonZeroFile(t, filepath.Join(aliasDir, "blob.bin"), 8192)

	privateAlias := "/private" + aliasDir
	if err := plan.SavePlan(dataDir, &plan.Plan{
		Version: 1,
		Items: []plan.PlanEntry{
			{
				ID:          "existing-alias",
				Title:       "OldAlias",
				Action:      plan.ActionTrash,
				DisplayPath: privateAlias,
				Paths:       []string{privateAlias},
				PhysBytes:   4096,
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	root = newRootCmd(home)
	out.Reset()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{
		"--data-dir", dataDir,
		"plan", "add", aliasDir,
		"--action", "trash",
		"--title", "UpdatedAlias",
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("plan add /tmp alias failed: %v", err)
	}
	p, _, err := plan.LoadPlan(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 1 {
		t.Fatalf("expected idempotent update (1 item), got %d: %+v", len(p.Items), p.Items)
	}
	if p.Items[0].Title != "UpdatedAlias" || p.Items[0].Paths[0] != privateAlias {
		t.Fatalf("unexpected updated alias plan item: %+v", p.Items[0])
	}
}

func TestImportFindingsIncrementalPreservesUnknownFieldsAndRejectsCorrupt(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}

	existing := `{
  "updated_at": "2026-12-10T00:00:00Z",
  "custom_top": "keep-top",
  "findings": [
    {
      "path": "~/Library/Caches/OldEntry",
      "title": "OldEntry",
      "category": "缓存",
      "risk": "safe",
      "re_download_cost": "zero",
      "action_mode": "trash",
      "recommended_action": "trash",
      "explain": "old",
      "custom_old": 123
    }
  ]
}`
	if err := os.WriteFile(dossier.FindingsPath(dataDir), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}

	incomingFile := filepath.Join(tmp, "incoming.json")
	if err := os.WriteFile(incomingFile, []byte(`[
  {
    "path": "~/Library/Caches/NewEntry",
    "title": "NewEntry",
    "category": "缓存",
    "risk": "safe",
    "re_download_cost": "zero",
    "action_mode": "trash",
    "recommended_action": "keep",
    "explain": "new",
    "suppress_review": true,
    "custom_new": "keep-new"
  }
]`), 0o644); err != nil {
		t.Fatal(err)
	}

	origData := flagDataDir
	defer func() { flagDataDir = origData }()

	root := newRootCmd(home)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"--data-dir", dataDir, "import-findings", incomingFile})
	if err := root.Execute(); err != nil {
		t.Fatalf("incremental import-findings failed: %v", err)
	}

	raw, err := os.ReadFile(dossier.FindingsPath(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{`"custom_top": "keep-top"`, `"custom_old": 123`, `"custom_new": "keep-new"`, `"suppress_review": true`} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected merged findings.json to preserve %s, got:\n%s", want, text)
		}
	}

	// Corrupted findings.json must still abort without overwriting
	corrupt := "{broken-findings"
	if err := os.WriteFile(dossier.FindingsPath(dataDir), []byte(corrupt), 0o644); err != nil {
		t.Fatal(err)
	}
	root = newRootCmd(home)
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"--data-dir", dataDir, "import-findings", incomingFile})
	if err := root.Execute(); err == nil {
		t.Fatalf("expected incremental import-findings to fail on corrupted findings.json")
	}
	gotCorrupt, _ := os.ReadFile(dossier.FindingsPath(dataDir))
	if string(gotCorrupt) != corrupt {
		t.Fatalf("corrupted findings.json must not be overwritten")
	}
}

func TestPlanAddRechecksExistingBackupRootOverlap(t *testing.T) {
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	backupRoot := filepath.Join(tmp, "cold-backups")
	nestedTarget := filepath.Join(backupRoot, "nested-item")
	if err := os.MkdirAll(nestedTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	writeNonZeroFile(t, filepath.Join(nestedTarget, "data.bin"), 4096)

	if err := plan.SavePlan(dataDir, &plan.Plan{
		Version:    1,
		BackupRoot: backupRoot,
		Items:      []plan.PlanEntry{},
	}); err != nil {
		t.Fatal(err)
	}

	origData := flagDataDir
	defer func() { flagDataDir = origData }()

	// Adding a path inside existing plan.BackupRoot without --backup-root must be rejected
	root := newRootCmd(home)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"--data-dir", dataDir, "plan", "add", nestedTarget})
	if err := root.Execute(); err == nil {
		t.Fatalf("expected plan add to reject target overlapping existing BackupRoot")
	}

	p, _, err := plan.LoadPlan(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 0 {
		t.Fatalf("plan.json must remain unchanged when BackupRoot overlap is rejected, got: %+v", p.Items)
	}
}

func TestStatusDossierAndServeSnapshotFlags(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	cfgPath := filepath.Join(tmp, "config.yaml")
	targetDir := filepath.Join(tmp, "targeted-root")

	if err := config.Save(cfgPath, config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}

	fullSnap := &snapshot.Snapshot{
		ID:        "2026-12-01T10-00-00",
		CreatedAt: "2026-12-01T10:00:00Z",
		Scope:     snapshot.ScopeFull,
		System:    macos.SystemContext{HomeDir: home},
		Scan:      scanner.ScanResult{TotalPhys: 5 << 30},
	}
	targetedSnap := &snapshot.Snapshot{
		ID:        "2026-12-02T10-00-00-targeted",
		CreatedAt: "2026-12-02T10:00:00Z",
		Scope:     snapshot.ScopeTargeted,
		Targets:   []string{targetDir},
		System:    macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			TotalPhys: 50 << 20,
			Dirs: []scanner.DirEntry{
				{Path: targetDir, Phys: 50 << 20, Files: 5, MTime: 1700000000},
				{Path: filepath.Join(targetDir, "cache-30mb"), Phys: 30 << 20, Files: 3, MTime: 1700000000},
			},
		},
	}
	if _, err := snapshot.Save(dataDir, fullSnap, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshot.Save(dataDir, targetedSnap, 10); err != nil {
		t.Fatal(err)
	}

	origCfg, origData := flagConfig, flagDataDir
	defer func() { flagConfig, flagDataDir = origCfg, origData }()

	// 1. status defaults to latest (targeted) and reports scope + history counts + targeted candidate
	var out bytes.Buffer
	root := newRootCmd(home)
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"--config", cfgPath, "--data-dir", dataDir, "status"})
	if err := root.Execute(); err != nil {
		t.Fatalf("status failed: %v", err)
	}
	statusTxt := out.String()
	for _, want := range []string{targetedSnap.ID, "定向扫描", "全盘 1 份，定向 1 份", "cache-30mb"} {
		if !strings.Contains(statusTxt, want) {
			t.Fatalf("expected status output to contain %q, got:\n%s", want, statusTxt)
		}
	}

	// 2. dossier --snapshot targeted defaults to 10 MiB threshold and extracts 30 MiB suspect
	out.Reset()
	rootDos := newRootCmd(home)
	rootDos.SetOut(&out)
	rootDos.SetErr(&out)
	rootDos.SetArgs([]string{"--config", cfgPath, "--data-dir", dataDir, "dossier", "--snapshot", targetedSnap.ID})
	if err := rootDos.Execute(); err != nil {
		t.Fatalf("dossier --snapshot failed: %v", err)
	}
	var dos dossier.Dossier
	if err := json.Unmarshal(out.Bytes(), &dos); err != nil {
		t.Fatalf("unmarshal dossier output failed: %v\n%s", err, out.String())
	}
	if dos.SnapshotID != targetedSnap.ID || len(dos.Suspects) != 1 || dos.Suspects[0].Path != filepath.Join(targetDir, "cache-30mb") {
		t.Fatalf("unexpected targeted dossier output: %+v", dos)
	}

	// 3. serve --snapshot rejects missing/invalid snapshot ID before starting HTTP server
	out.Reset()
	rootServe := newRootCmd(home)
	rootServe.SetOut(&out)
	rootServe.SetErr(&out)
	rootServe.SetArgs([]string{"--config", cfgPath, "--data-dir", dataDir, "serve", "--snapshot", "2099-01-01T00-00-00"})
	if err := rootServe.Execute(); err == nil {
		t.Fatalf("expected serve --snapshot with missing ID to fail")
	}
}
