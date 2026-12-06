package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/northsea4/disklens/internal/macos"
	"github.com/northsea4/disklens/internal/plan"
)

func TestRedlineAndSymlinkProtection(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "Library/Application Support/MobileSync/Backup"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "Library/Caches/Homebrew"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "dev/proj/node_modules"), 0o755); err != nil {
		t.Fatal(err)
	}

	blocked := []string{
		"/",
		"/System",
		"/System/Library/CoreServices",
		"/Applications",
		"/Library",
		"/Users",
		"/opt/homebrew",
		"~",
		"~/Library",
		"~/Library/Application Support",
		"~/Library/Containers",
		"~/Library/Group Containers",
		"~/Desktop",
		"~/Documents",
		"~/Downloads",
		"~/Pictures",
		"~/dev",
		"~/.ssh",
		"~/.ssh/id_ed25519",
		"~/.gnupg",
		"~/Library/Keychains",
		"~/Library/Application Support/MobileSync",
		"~/Library/Application Support/MobileSync/Backup",
		"~/Library/Containers/com.tencent.qq",
		"~/Library/Containers/com.tencent.xinWeChat",
		"~/Library/Group Containers/HUAQ24HBR6.dev.orbstack",
		"~/Library/Application Support/Google/Chrome",
	}
	for _, p := range blocked {
		if err := CheckRedline(home, p); err == nil {
			t.Fatalf("expected redline error for %q, got nil", p)
		}
	}

	// Symlink traversal escape into ~/.ssh must be blocked
	linkDir := filepath.Join(tmp, "escape")
	if err := os.Symlink(filepath.Join(home, ".ssh"), linkDir); err != nil {
		t.Fatal(err)
	}
	if err := CheckRedline(home, filepath.Join(linkDir, "id_rsa")); err == nil {
		t.Fatalf("expected symlink escape into ~/.ssh to be blocked")
	}

	// Legitimate cache & artifact leaf dirs must pass
	allowed := []string{
		"~/Library/Caches/Homebrew",
		"~/dev/proj/node_modules",
		"~/Library/Application Support/Google/Chrome/Default/Service Worker/CacheStorage",
	}
	for _, p := range allowed {
		if err := CheckRedline(home, p); err != nil {
			t.Fatalf("expected %q to pass redline check, got %v", p, err)
		}
	}
}

func TestCommandWhitelistBlocksInjection(t *testing.T) {
	if !IsCommandAllowed("pnpm store prune") {
		t.Fatalf("expected pnpm store prune to be allowed")
	}
	for _, evil := range []string{
		"pnpm store prune && rm -rf /",
		"pnpm store prune; whoami",
		"rm -rf ~/Library/Caches",
		"$(whoami)",
	} {
		if IsCommandAllowed(evil) {
			t.Fatalf("expected injected command %q to be rejected", evil)
		}
	}
}

func TestColdBackupRestoreRoundtripAndHistoryUpdate(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	backupRoot := filepath.Join(tmp, "ext_vol")
	fakeTrash := filepath.Join(tmp, "fake_trash")
	for _, d := range []string{home, dataDir, backupRoot, fakeTrash} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Populate a target directory with regular files, nested subdirs, and a relative symlink
	targetDir := filepath.Join(home, "Library/Application Support/OldApp")
	if err := os.MkdirAll(filepath.Join(targetDir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetDir, "data.bin"), []byte("hello-cold-backup"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetDir, "nested", "cfg.txt"), []byte("keep-me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("data.bin", filepath.Join(targetDir, "link.bin")); err != nil {
		t.Fatal(err)
	}

	// Also create a standard trash target
	cacheDir := filepath.Join(home, "Library/Caches/TestCache")
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cacheDir, "tmp.dat"), []byte("123"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := &plan.Plan{
		Version:    1,
		BackupRoot: backupRoot,
		Items: []plan.PlanEntry{
			{
				ID:          "old-app",
				Title:       "OldApp Data",
				Action:      plan.ActionBackupThenTrash,
				DisplayPath: "~/Library/Application Support/OldApp",
				Paths:       []string{"~/Library/Application Support/OldApp"},
				PhysBytes:   4096,
			},
			{
				ID:          "test-cache",
				Title:       "TestCache",
				Action:      plan.ActionTrash,
				DisplayPath: "~/Library/Caches/TestCache",
				Paths:       []string{"~/Library/Caches/TestCache"},
				PhysBytes:   1024,
			},
			{
				ID:          "pnpm-prune",
				Title:       "pnpm store prune",
				Action:      plan.ActionCommand,
				DisplayPath: "[CLI命令] pnpm store prune",
				Command:     "pnpm store prune",
				PhysBytes:   2048,
			},
			{
				ID:          "keep-me",
				Title:       "Kept Item",
				Action:      plan.ActionKeep,
				DisplayPath: "~/Library/Caches/Kept",
			},
		},
	}
	if err := plan.SavePlan(dataDir, p); err != nil {
		t.Fatal(err)
	}

	var outBuf bytes.Buffer
	var ranCmds [][]string
	opts := Options{
		HomeDir:            home,
		DataDir:            dataDir,
		Apply:              true,
		BackupReserveBytes: 1024,
		Out:                &outBuf,
		RunningAppsFn:      func() []string { return nil },
		DiskUsageFn: func(path string) (macos.DiskUsage, error) {
			return macos.DiskUsage{Path: path, FSType: "exfat", FreeBytes: 100 << 20, TotalBytes: 200 << 20}, nil
		},
		TrashFn: func(absPath string) error {
			return os.Rename(absPath, filepath.Join(fakeTrash, filepath.Base(absPath)+"_trashed"))
		},
		CommandRunnerFn: func(ctx context.Context, argv []string) (string, error) {
			if len(argv) > 0 && argv[0] == "tar" {
				return runBoundedCommand(ctx, argv)
			}
			ranCmds = append(ranCmds, argv)
			return "ok", nil
		},
	}

	rep, err := Run(context.Background(), p, opts)
	if err != nil {
		t.Fatalf("Run failed: %v (issues=%+v)", err, rep.Issues)
	}
	if rep.HasErrors || rep.BackupSession == "" {
		t.Fatalf("unexpected report errors or empty backup session: %+v", rep)
	}
	if len(ranCmds) != 1 || strings.Join(ranCmds[0], " ") != "pnpm store prune" {
		t.Fatalf("expected whitelisted command execution, got %+v", ranCmds)
	}
	if !strings.Contains(outBuf.String(), "不经过系统废纸篓") {
		t.Fatalf("expected non-trash warning for CLI purge, got %s", outBuf.String())
	}

	// Originals must have been moved to fakeTrash (not on disk)
	if _, err := os.Lstat(targetDir); !os.IsNotExist(err) {
		t.Fatalf("expected OldApp source dir to be moved to trash")
	}
	if _, err := os.Lstat(cacheDir); !os.IsNotExist(err) {
		t.Fatalf("expected TestCache source dir to be moved to trash")
	}

	// manifest.json and restore.sh exist
	mRaw, err := os.ReadFile(filepath.Join(rep.BackupSession, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var man Manifest
	if err := json.Unmarshal(mRaw, &man); err != nil {
		t.Fatal(err)
	}
	if len(man.Items) != 1 || !man.Items[0].Trashed || man.Items[0].SHA256 == "" {
		t.Fatalf("unexpected manifest: %+v", man)
	}

	// Execute real restore.sh and verify full content + symlink restoration
	restoreCmd := exec.Command("bash", filepath.Join(rep.BackupSession, "restore.sh"))
	if out, err := restoreCmd.CombinedOutput(); err != nil {
		t.Fatalf("restore.sh failed: %v\n%s", err, string(out))
	}
	gotData, err := os.ReadFile(filepath.Join(targetDir, "data.bin"))
	if err != nil || string(gotData) != "hello-cold-backup" {
		t.Fatalf("restored data.bin mismatch: err=%v data=%q", err, string(gotData))
	}
	if linkTarget, err := os.Readlink(filepath.Join(targetDir, "link.bin")); err != nil || linkTarget != "data.bin" {
		t.Fatalf("restored symlink mismatch: err=%v target=%q", err, linkTarget)
	}

	// Verify history.json recorded 3 completed entries & plan.json pruned completed items
	hf, err := plan.LoadHistory(dataDir)
	if err != nil || len(hf.Entries) != 3 {
		t.Fatalf("expected 3 history entries, got err=%v entries=%+v", err, hf)
	}
	reloadedPlan, _, err := plan.LoadPlan(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	// Only the "keep" item remains in plan.json (all executed items removed)
	if len(reloadedPlan.Items) != 1 || reloadedPlan.Items[0].ID != "keep-me" {
		t.Fatalf("expected only keep-me remaining in plan.json, got %+v", reloadedPlan.Items)
	}
}

func TestColdBackupGzipModeAndRestore(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	backupRoot := filepath.Join(tmp, "ext")
	fakeTrash := filepath.Join(tmp, "trash")
	srcDir := filepath.Join(home, "Library/Caches/GzipApp")
	for _, d := range []string{srcDir, dataDir, backupRoot, fakeTrash} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(srcDir, "payload.txt"), []byte("gzip-cold-backup"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := &plan.Plan{
		Version:    1,
		BackupRoot: backupRoot,
		Items: []plan.PlanEntry{{
			ID:          "gzip-app",
			Title:       "GzipApp",
			Action:      plan.ActionBackupThenTrash,
			DisplayPath: "~/Library/Caches/GzipApp",
			Paths:       []string{"~/Library/Caches/GzipApp"},
			PhysBytes:   1024,
		}},
	}
	if err := plan.SavePlan(dataDir, p); err != nil {
		t.Fatal(err)
	}

	rep, err := Run(context.Background(), p, Options{
		HomeDir:            home,
		DataDir:            dataDir,
		Apply:              true,
		Gzip:               true,
		SkipBackupSpaceReserve: true,
		RunningAppsFn:      func() []string { return nil },
		TrashFn: func(absPath string) error {
			return os.Rename(absPath, filepath.Join(fakeTrash, filepath.Base(absPath)))
		},
	})
	if err != nil {
		t.Fatalf("gzip cold backup failed: %v", err)
	}
	if len(rep.HistoryEntries) != 1 || !strings.HasSuffix(rep.HistoryEntries[0].ArchivePath, ".tar.gz") {
		t.Fatalf("expected .tar.gz archive, got %+v", rep.HistoryEntries)
	}
	cmd := exec.Command("bash", filepath.Join(rep.BackupSession, "restore.sh"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("gzip restore.sh failed: %v\n%s", err, string(out))
	}
	got, err := os.ReadFile(filepath.Join(srcDir, "payload.txt"))
	if err != nil || string(got) != "gzip-cold-backup" {
		t.Fatalf("restored gzip payload mismatch: err=%v got=%q", err, string(got))
	}
}

func TestDryRunLeavesDiskAndHistoryUntouched(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	target := filepath.Join(home, "Library/Caches/Foo")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}

	p := &plan.Plan{
		Version: 1,
		Items: []plan.PlanEntry{
			{ID: "foo", Title: "Foo", Action: plan.ActionTrash, DisplayPath: "~/Library/Caches/Foo", Paths: []string{"~/Library/Caches/Foo"}},
		},
	}
	if err := plan.SavePlan(dataDir, p); err != nil {
		t.Fatal(err)
	}

	trashed := false
	rep, err := Run(context.Background(), p, Options{
		HomeDir:       home,
		DataDir:       dataDir,
		Apply:         false,
		RunningAppsFn: func() []string { return nil },
		TrashFn: func(absPath string) error {
			trashed = true
			return nil
		},
	})
	if err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if !rep.DryRun || trashed {
		t.Fatalf("expected dry-run without touching trash")
	}
	hf, err := plan.LoadHistory(dataDir)
	if err != nil || len(hf.Entries) != 0 {
		t.Fatalf("expected empty history after dry-run, got %+v", hf)
	}
}
