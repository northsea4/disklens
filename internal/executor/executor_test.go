package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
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
		"/system/library",
		"/bin",
		"/sbin/mount",
		"/usr/bin",
		"/etc/hosts",
		"/Applications",
		"/Library",
		"/Library/Keychains",
		"/Users",
		"/opt/homebrew",
		"~",
		"~/Library",
		"~/Library/Application Support",
		"~/Library/Containers",
		"~/Library/Group Containers",
		"~/Desktop",
		"~/desktop",
		"~/Documents",
		"~/Downloads",
		"~/Pictures",
		"~/dev",
		"~/.ssh",
		"~/.SSH",
		"~/.ssh/id_ed25519",
		"~/.SSH/ID_RSA",
		"~/.gnupg",
		"~/Library/Keychains",
		"~/library/keychains/login.keychain-db",
		"~/Library/Application Support/MobileSync",
		"~/Library/Application Support/MobileSync/Backup",
		"~/Library/Application Support/mobilesync/backup",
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

	// Dangling symlink pointing into ~/.ssh must also be blocked
	dangling := filepath.Join(tmp, "dangling_ssh_link")
	if err := os.Symlink(filepath.Join(home, ".ssh", "nonexistent_key"), dangling); err != nil {
		t.Fatal(err)
	}
	if err := CheckRedline(home, dangling); err == nil {
		t.Fatalf("expected dangling symlink into ~/.ssh to be blocked")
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

func TestValidateRejectsCorruptHistoryBeforeSideEffects(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	target := filepath.Join(home, "Library/Caches/Foo")
	if err := os.MkdirAll(target, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plan.HistoryPath(dataDir), []byte("{corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := &plan.Plan{
		Version: 1,
		Items: []plan.PlanEntry{
			{ID: "foo", Title: "Foo", Action: plan.ActionTrash, DisplayPath: "~/Library/Caches/Foo", Paths: []string{"~/Library/Caches/Foo"}},
		},
	}
	trashed := false
	_, err := Run(context.Background(), p, Options{
		HomeDir:       home,
		DataDir:       dataDir,
		Apply:         true,
		RunningAppsFn: func() []string { return nil },
		TrashFn: func(absPath string) error {
			trashed = true
			return nil
		},
	})
	if err == nil {
		t.Fatalf("expected Run to reject corrupted history.json before executing")
	}
	if trashed {
		t.Fatalf("TrashFn must not be called when history.json is corrupted")
	}
}

func TestIncrementalPersistenceCancelAndColdBackupDashCollision(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	backupRoot := filepath.Join(tmp, "ext")
	fakeTrash := filepath.Join(tmp, "trash")
	c1 := filepath.Join(home, "Library/Caches/One")
	c2 := filepath.Join(home, "Library/Caches/Two")
	dashDir := filepath.Join(home, "Library/Caches/-dash-dir")
	sameSlugA := filepath.Join(home, "Library/Caches/Alpha")
	sameSlugB := filepath.Join(home, "Library/Caches/Beta")
	for _, d := range []string{c1, c2, dashDir, sameSlugA, sameSlugB, dataDir, backupRoot, fakeTrash} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dashDir, "x.txt"), []byte("dash-ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sameSlugA, "a.txt"), []byte("alpha"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sameSlugB, "b.txt"), []byte("beta"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Part A: cancellation after item 1 persists item 1 to history.json and prunes it from plan.json
	p1 := &plan.Plan{
		Version:    1,
		BackupRoot: backupRoot,
		Items: []plan.PlanEntry{
			{ID: "missing-backup", Title: "Missing", Action: plan.ActionBackupThenTrash, DisplayPath: "~/Library/Caches/Missing", Paths: []string{"~/Library/Caches/Missing"}},
			{ID: "item-one", Title: "One", Action: plan.ActionTrash, DisplayPath: "~/Library/Caches/One", Paths: []string{"~/Library/Caches/One"}},
			{ID: "item-two", Title: "Two", Action: plan.ActionTrash, DisplayPath: "~/Library/Caches/Two", Paths: []string{"~/Library/Caches/Two"}},
		},
	}
	if err := plan.SavePlan(dataDir, p1); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	rep1, err := Run(ctx, p1, Options{
		HomeDir:                home,
		DataDir:                dataDir,
		Apply:                  true,
		SkipBackupSpaceReserve: true,
		RunningAppsFn:          func() []string { return nil },
		TrashFn: func(absPath string) error {
			if err := os.Rename(absPath, filepath.Join(fakeTrash, filepath.Base(absPath))); err != nil {
				return err
			}
			cancel()
			return nil
		},
	})
	if err != nil {
		t.Fatalf("unexpected Run error on cancel: %v", err)
	}
	if !rep1.HasErrors || rep1.BackupSession != "" {
		t.Fatalf("expected cancellation error and no empty backup session dir for missing backup, got %+v", rep1)
	}
	hf, err := plan.LoadHistory(dataDir)
	if err != nil || len(hf.Entries) != 1 || hf.Entries[0].ID != "item-one" {
		t.Fatalf("expected only item-one in history.json (not missing-backup or item-two), got %+v (err=%v)", hf, err)
	}
	reloaded, _, err := plan.LoadPlan(dataDir)
	if err != nil || len(reloaded.Items) != 2 || reloaded.Items[0].ID != "missing-backup" || reloaded.Items[1].ID != "item-two" {
		t.Fatalf("expected item-one pruned and item-two preserved in plan.json, got %+v (err=%v)", reloaded, err)
	}
	if _, statErr := os.Lstat(c2); statErr != nil {
		t.Fatalf("expected item-two untouched after cancel: %v", statErr)
	}

	// Part B: dash-prefixed dir + colliding slug IDs cold backup & restore
	p2 := &plan.Plan{
		Version:    1,
		BackupRoot: backupRoot,
		Items: []plan.PlanEntry{
			{ID: "dash/item", Title: "Dash", Action: plan.ActionBackupThenTrash, DisplayPath: "~/Library/Caches/-dash-dir", Paths: []string{"~/Library/Caches/-dash-dir"}, PhysBytes: 512},
			{ID: "dash:item", Title: "Alpha", Action: plan.ActionBackupThenTrash, DisplayPath: "~/Library/Caches/Alpha", Paths: []string{"~/Library/Caches/Alpha"}, PhysBytes: 512},
			{ID: "dash*item", Title: "Beta", Action: plan.ActionBackupThenTrash, DisplayPath: "~/Library/Caches/Beta", Paths: []string{"~/Library/Caches/Beta"}, PhysBytes: 512},
		},
	}
	rep2, err := Run(context.Background(), p2, Options{
		HomeDir:                home,
		DataDir:                dataDir,
		Apply:                  true,
		SkipBackupSpaceReserve: true,
		RunningAppsFn:          func() []string { return nil },
		TrashFn: func(absPath string) error {
			return os.Rename(absPath, filepath.Join(fakeTrash, filepath.Base(absPath)+"_b"))
		},
	})
	if err != nil || rep2.HasErrors || len(rep2.HistoryEntries) != 3 {
		t.Fatalf("cold backup dash/collision failed: err=%v rep=%+v", err, rep2)
	}
	seenArc := make(map[string]bool)
	for _, he := range rep2.HistoryEntries {
		if seenArc[he.ArchivePath] {
			t.Fatalf("archive path collision: %s", he.ArchivePath)
		}
		seenArc[he.ArchivePath] = true
	}
	if out, err := exec.Command("bash", filepath.Join(rep2.BackupSession, "restore.sh")).CombinedOutput(); err != nil {
		t.Fatalf("restore.sh failed: %v\n%s", err, string(out))
	}
	gotDash, err := os.ReadFile(filepath.Join(dashDir, "x.txt"))
	if err != nil || string(gotDash) != "dash-ok" {
		t.Fatalf("restored dash-dir mismatch: err=%v got=%q", err, string(gotDash))
	}
}

func TestMultiHopDanglingSymlinkAndBackupRootValidationAndSessionUniqueness(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	backupRoot := filepath.Join(home, "backups")
	fakeTrash := filepath.Join(tmp, "trash")
	src1 := filepath.Join(home, "Library/Caches/App1")
	src2 := filepath.Join(home, "Library/Caches/App2")
	for _, d := range []string{filepath.Join(home, ".ssh"), src1, src2, dataDir, backupRoot, fakeTrash} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Multi-hop dangling symlink into ~/.ssh and dangling ancestor symlink
	hop2 := filepath.Join(tmp, "hop2")
	hop1 := filepath.Join(tmp, "hop1")
	if err := os.Symlink(filepath.Join(home, ".ssh", "missing_key"), hop2); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(hop2, hop1); err != nil {
		t.Fatal(err)
	}
	if err := CheckRedline(home, hop1); err == nil {
		t.Fatalf("expected multi-hop dangling symlink into ~/.ssh to be blocked")
	}
	dirLink := filepath.Join(tmp, "dir_hop")
	if err := os.Symlink(filepath.Join(home, ".ssh", "nonexistent_dir"), dirLink); err != nil {
		t.Fatal(err)
	}
	if err := CheckRedline(home, filepath.Join(dirLink, "sub/secret")); err == nil {
		t.Fatalf("expected dangling ancestor symlink into ~/.ssh to be blocked")
	}

	// 2. BackupRoot redline & overlap checks + ~/ expansion
	pOverlap := &plan.Plan{
		Version:    1,
		BackupRoot: "~/Library/Caches/App1/sub_backup",
		Items: []plan.PlanEntry{
			{ID: "app1", Title: "App1", Action: plan.ActionBackupThenTrash, DisplayPath: "~/Library/Caches/App1", Paths: []string{"~/Library/Caches/App1"}, PhysBytes: 100},
		},
	}
	repOverlap, err := Validate(pOverlap, Options{HomeDir: home, RunningAppsFn: func() []string { return nil }})
	if err != nil || !repOverlap.HasErrors {
		t.Fatalf("expected Validate to reject overlapping backup_root, got err=%v rep=%+v", err, repOverlap)
	}
	if _, err := CheckBackupRoot(home, "~/.ssh/backups", pOverlap); err == nil {
		t.Fatalf("expected CheckBackupRoot to reject redline ~/.ssh")
	}

	// 3. uint64 overflow protection on totalBackupBytes
	pOverflow := &plan.Plan{
		Version:    1,
		BackupRoot: "~/backups",
		Items: []plan.PlanEntry{
			{ID: "o1", Title: "O1", Action: plan.ActionBackupThenTrash, DisplayPath: "~/Library/Caches/App1", Paths: []string{"~/Library/Caches/App1"}, PhysBytes: math.MaxUint64 - 10},
			{ID: "o2", Title: "O2", Action: plan.ActionBackupThenTrash, DisplayPath: "~/Library/Caches/App2", Paths: []string{"~/Library/Caches/App2"}, PhysBytes: 100},
		},
	}
	repOverflow, err := Validate(pOverflow, Options{
		HomeDir:       home,
		RunningAppsFn: func() []string { return nil },
		DiskUsageFn: func(path string) (macos.DiskUsage, error) {
			return macos.DiskUsage{Path: path, FSType: "apfs", FreeBytes: 10 << 30}, nil
		},
	})
	if err != nil || !repOverflow.HasErrors {
		t.Fatalf("expected Validate to catch uint64 overflow, got err=%v rep=%+v", err, repOverflow)
	}

	// 4. Same-second consecutive Run calls create distinct session dirs (no manifest overwrite)
	if err := os.WriteFile(filepath.Join(src1, "a.txt"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src2, "b.txt"), []byte("2"), 0o644); err != nil {
		t.Fatal(err)
	}
	runOpts := Options{
		HomeDir:                home,
		DataDir:                dataDir,
		BackupRoot:             "~/backups",
		Apply:                  true,
		SkipBackupSpaceReserve: true,
		RunningAppsFn:          func() []string { return nil },
		TrashFn: func(absPath string) error {
			return os.Rename(absPath, filepath.Join(fakeTrash, filepath.Base(absPath)))
		},
	}
	repA, err := Run(context.Background(), &plan.Plan{
		Version: 1,
		Items:   []plan.PlanEntry{{ID: "same", Title: "App1", Action: plan.ActionBackupThenTrash, DisplayPath: "~/Library/Caches/App1", Paths: []string{"~/Library/Caches/App1"}}},
	}, runOpts)
	if err != nil || repA.HasErrors {
		t.Fatalf("runA failed: err=%v rep=%+v", err, repA)
	}
	repB, err := Run(context.Background(), &plan.Plan{
		Version: 1,
		Items:   []plan.PlanEntry{{ID: "same", Title: "App2", Action: plan.ActionBackupThenTrash, DisplayPath: "~/Library/Caches/App2", Paths: []string{"~/Library/Caches/App2"}}},
	}, runOpts)
	if err != nil || repB.HasErrors {
		t.Fatalf("runB failed: err=%v rep=%+v", err, repB)
	}
	if repA.BackupSession == repB.BackupSession {
		t.Fatalf("expected distinct backup session dirs even within same second, both got %s", repA.BackupSession)
	}
	if _, err := os.Stat(filepath.Join(repA.BackupSession, "manifest.json")); err != nil {
		t.Fatalf("first session manifest lost: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repB.BackupSession, "manifest.json")); err != nil {
		t.Fatalf("second session manifest missing: %v", err)
	}
}

func TestCheckRedlineTempRootsBlockedButChildrenAllowed(t *testing.T) {
	home := "/Users/alice"
	blocked := []string{
		"/private/tmp",
		"/tmp",
		"/private/var",
		"/private/var/tmp",
		"/private/var/folders",
	}
	for _, p := range blocked {
		if err := CheckRedline(home, p); err == nil {
			t.Fatalf("expected temp/var root %q to be blocked by exactRedlines", p)
		}
	}

	allowed := []string{
		"/private/tmp/my-build-cache",
		"/private/tmp/huge.iso",
		"/tmp/huge.iso",
		"/private/var/tmp/old-dump.tar",
		"/private/var/folders/xx/yy/T/scratch.bin",
	}
	for _, p := range allowed {
		if err := CheckRedline(home, p); err != nil {
			t.Fatalf("expected child path %q to be allowed, got error: %v", p, err)
		}
	}
}

func TestSingleFileTrashAndBackupThenTrash(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	backupRoot := filepath.Join(tmp, "backups")
	fakeTrash := filepath.Join(tmp, "trash")
	downloadsDir := filepath.Join(home, "Downloads")
	for _, d := range []string{downloadsDir, dataDir, backupRoot, fakeTrash} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// 1. ActionTrash on standalone file
	trashFile := filepath.Join(downloadsDir, "old-installer.dmg")
	if err := os.WriteFile(trashFile, []byte("dmg-payload-12345"), 0o644); err != nil {
		t.Fatal(err)
	}
	var trashedPaths []string
	trashPlan := &plan.Plan{
		Version: 1,
		Items: []plan.PlanEntry{
			{
				ID:          "single-trash",
				Title:       "Old Installer",
				Action:      plan.ActionTrash,
				DisplayPath: "~/Downloads/old-installer.dmg",
				Paths:       []string{"~/Downloads/old-installer.dmg"},
				PhysBytes:   17,
			},
		},
	}
	repTrash, err := Run(context.Background(), trashPlan, Options{
		HomeDir:       home,
		DataDir:       dataDir,
		Apply:         true,
		RunningAppsFn: func() []string { return nil },
		TrashFn: func(absPath string) error {
			trashedPaths = append(trashedPaths, absPath)
			return os.Rename(absPath, filepath.Join(fakeTrash, filepath.Base(absPath)))
		},
	})
	if err != nil || repTrash.HasErrors || !repTrash.CompletedIDs["single-trash"] {
		t.Fatalf("single-file ActionTrash failed: err=%v rep=%+v", err, repTrash)
	}
	if len(trashedPaths) != 1 || trashedPaths[0] != trashFile {
		t.Fatalf("expected trashed path %q, got %+v", trashFile, trashedPaths)
	}
	if _, err := os.Stat(trashFile); !os.IsNotExist(err) {
		t.Fatalf("expected single file removed from original location, stat err=%v", err)
	}

	// 2. ActionBackupThenTrash on standalone file: tar + verify + SHA256 + manifest + restore.sh + round-trip restore
	backupFile := filepath.Join(downloadsDir, "important-dump.bin")
	payload := bytes.Repeat([]byte("disklens-single-file-backup-payload\n"), 256)
	if err := os.WriteFile(backupFile, payload, 0o644); err != nil {
		t.Fatal(err)
	}
	backupPlan := &plan.Plan{
		Version:    1,
		BackupRoot: backupRoot,
		Items: []plan.PlanEntry{
			{
				ID:          "single-backup",
				Title:       "Important Dump",
				Action:      plan.ActionBackupThenTrash,
				DisplayPath: "~/Downloads/important-dump.bin",
				Paths:       []string{"~/Downloads/important-dump.bin"},
				PhysBytes:   uint64(len(payload)),
			},
		},
	}
	valRep, err := Validate(backupPlan, Options{
		HomeDir:       home,
		DataDir:       dataDir,
		RunningAppsFn: func() []string { return nil },
		DiskUsageFn: func(path string) (macos.DiskUsage, error) {
			return macos.DiskUsage{Path: path, FSType: "apfs", FreeBytes: 20 << 30}, nil
		},
	})
	if err != nil || valRep.HasErrors {
		t.Fatalf("Validate on single-file backup plan failed: err=%v rep=%+v", err, valRep)
	}

	repBackup, err := Run(context.Background(), backupPlan, Options{
		HomeDir:                home,
		DataDir:                dataDir,
		BackupRoot:             backupRoot,
		Apply:                  true,
		SkipBackupSpaceReserve: true,
		RunningAppsFn:          func() []string { return nil },
		TrashFn: func(absPath string) error {
			return os.Rename(absPath, filepath.Join(fakeTrash, filepath.Base(absPath)))
		},
	})
	if err != nil || repBackup.HasErrors || !repBackup.CompletedIDs["single-backup"] {
		t.Fatalf("single-file ActionBackupThenTrash failed: err=%v rep=%+v", err, repBackup)
	}
	if _, err := os.Stat(backupFile); !os.IsNotExist(err) {
		t.Fatalf("expected backed-up single file to be trashed, stat err=%v", err)
	}

	// Verify manifest.json and run restore.sh to confirm byte-for-byte restoration
	manifestRaw, err := os.ReadFile(filepath.Join(repBackup.BackupSession, "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest.json failed: %v", err)
	}
	var m Manifest
	if err := json.Unmarshal(manifestRaw, &m); err != nil {
		t.Fatalf("unmarshal manifest.json failed: %v", err)
	}
	if len(m.Items) != 1 || !m.Items[0].Trashed || m.Items[0].SHA256 == "" {
		t.Fatalf("unexpected manifest items: %+v", m.Items)
	}

	restoreCmd := exec.Command("bash", filepath.Join(repBackup.BackupSession, "restore.sh"))
	if out, err := restoreCmd.CombinedOutput(); err != nil {
		t.Fatalf("restore.sh failed: %v\n%s", err, string(out))
	}
	restored, err := os.ReadFile(backupFile)
	if err != nil {
		t.Fatalf("read restored single file failed: %v", err)
	}
	if !bytes.Equal(restored, payload) {
		t.Fatalf("restored single file payload mismatch: got %d bytes, want %d bytes", len(restored), len(payload))
	}
}
