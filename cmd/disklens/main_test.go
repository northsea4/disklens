package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/northsea4/disklens/internal/config"
	"github.com/northsea4/disklens/internal/dossier"
	"github.com/northsea4/disklens/internal/macos"
	"github.com/northsea4/disklens/internal/plan"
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
