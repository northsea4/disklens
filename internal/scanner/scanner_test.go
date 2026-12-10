package scanner

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanPathHardlinkDedupAndExclude(t *testing.T) {
	tmp := t.TempDir()
	keepDir := filepath.Join(tmp, "keep")
	skipDir := filepath.Join(tmp, "skip")
	if err := os.MkdirAll(keepDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(skipDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Create a 1 MiB file + hardlink in keepDir, and a 1 MiB file in skipDir
	buf := make([]byte, 1024*1024)
	for i := range buf {
		buf[i] = byte(i % 251)
	}
	f1 := filepath.Join(keepDir, "a.bin")
	f2 := filepath.Join(keepDir, "a_hardlink.bin")
	fSkip := filepath.Join(skipDir, "ignored.bin")

	if err := os.WriteFile(f1, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(f1, f2); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fSkip, buf, 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := ScanPath(tmp, Options{
		MinDirBytes:  1024,
		MinFileBytes: 512 * 1024,
		Threads:      4,
		Excludes:     []string{skipDir},
	})
	if err != nil {
		t.Fatalf("ScanPath failed: %v", err)
	}

	if res.TotalFiles != 1 {
		t.Fatalf("expected 1 deduplicated file (excluding skipDir), got %d", res.TotalFiles)
	}
	if res.TotalApp != 1024*1024 {
		t.Fatalf("expected apparent 1MiB, got %d", res.TotalApp)
	}
	if len(res.LargeFiles) != 1 {
		t.Fatalf("expected 1 large file, got %d", len(res.LargeFiles))
	}
}

func TestScanTargetListReportsNonNotExistErrors(t *testing.T) {
	tmp := t.TempDir()
	existingDir := filepath.Join(tmp, "ok")
	failDir := filepath.Join(tmp, "failscan")
	missingFnDir := filepath.Join(tmp, "vanished")
	for _, d := range []string{existingDir, failDir, missingFnDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tooLongPath := filepath.Join(tmp, strings.Repeat("a", 2000))
	notExistPath := filepath.Join(tmp, "does-not-exist")

	var progress []string
	targets := []scanTarget{
		{label: "missing", path: notExistPath},
		{label: "stat-err", path: tooLongPath},
		{label: "vanished", path: missingFnDir},
		{label: "scan-err", path: failDir},
		{label: "ok", path: existingDir},
	}

	res := scanTargetList(targets, SystemScanOptions{
		OnProgress: func(msg string) {
			progress = append(progress, msg)
		},
	}, func(path string, opts Options) (*ScanResult, error) {
		switch path {
		case missingFnDir:
			return nil, os.ErrNotExist
		case failDir:
			return nil, errors.New("permission denied")
		default:
			return &ScanResult{
				TotalPhys:  1024,
				TotalFiles: 2,
				Dirs:       []DirEntry{{Path: path, Phys: 1024, Files: 2}},
			}, nil
		}
	})

	if res.Errors != 2 {
		t.Fatalf("expected 2 errors (stat-err + scan-err, ignoring ErrNotExist), got %d (progress=%v)", res.Errors, progress)
	}
	if len(res.Dirs) != 1 || res.Dirs[0].Path != existingDir {
		t.Fatalf("expected only existingDir in result, got %+v", res.Dirs)
	}
	var warnCount int
	for _, m := range progress {
		if strings.HasPrefix(m, "警告：") {
			warnCount++
		}
	}
	if warnCount != 2 {
		t.Fatalf("expected 2 warning progress messages, got %d (%v)", warnCount, progress)
	}
}

func TestScanPathSkipsExcludedRoot(t *testing.T) {
	tmp := t.TempDir()
	if err := os.WriteFile(filepath.Join(tmp, "big.bin"), make([]byte, 2048), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := ScanPath(tmp, Options{
		MinDirBytes:  100,
		MinFileBytes: 100,
		Threads:      2,
		Excludes:     []string{tmp},
	})
	if err != nil {
		t.Fatalf("ScanPath on excluded root failed: %v", err)
	}
	if res.TotalFiles != 0 || len(res.Dirs) != 0 {
		t.Fatalf("expected empty scan result when root is in Excludes, got %+v", res)
	}
}

func TestBuildMacOSTargetsDefaultDedupAndPruning(t *testing.T) {
	home := "/Users/alice"
	targets := buildMacOSTargets(home, SystemScanOptions{
		HomeDir: home,
		ScanIncludes: []string{
			"/tmp",              // symlink -> /private/tmp, should dedup
			"~/Downloads",       // covered by ~ (excluding ~/Library)
			"~/Library/Caches",  // covered by ~/Library
			"/private/tmp/work", // covered by /private/tmp
			"/Volumes/Extra",    // new root, must be kept
		},
	})

	paths := make(map[string]int, len(targets))
	for _, tg := range targets {
		paths[tg.path]++
	}

	for _, mustHave := range []string{
		"/Applications",
		"/Library",
		"/opt",
		"/private/var",
		"/private/tmp",
		"/Users/Shared",
		home,
		filepath.Join(home, "Library"),
		"/Volumes/Extra",
	} {
		if paths[mustHave] != 1 {
			t.Fatalf("expected target %q exactly once, got count=%d (all=%+v)", mustHave, paths[mustHave], paths)
		}
	}
	for _, mustPrune := range []string{
		"/tmp",
		filepath.Join(home, "Downloads"),
		filepath.Join(home, "Library", "Caches"),
		"/private/tmp/work",
	} {
		if paths[mustPrune] != 0 {
			t.Fatalf("expected target %q to be pruned, got all=%+v", mustPrune, paths)
		}
	}
}

func TestBuildMacOSTargetsRootExcludeAndSymlink(t *testing.T) {
	home := "/Users/alice"
	targets := buildMacOSTargets(home, SystemScanOptions{
		HomeDir:      home,
		ScanExcludes: []string{"/tmp", "~/Library"},
		ScanIncludes: []string{"/private/tmp/sub", "~/Library/Caches"},
	})
	for _, tg := range targets {
		if tg.path == "/private/tmp" || tg.path == "/private/tmp/sub" {
			t.Fatalf("expected /private/tmp and its child to be skipped via /tmp exclude, got %+v", tg)
		}
		if tg.path == filepath.Join(home, "Library") || tg.path == filepath.Join(home, "Library", "Caches") {
			t.Fatalf("expected ~/Library and its child to be skipped via exclude, got %+v", tg)
		}
	}
}

func TestScanTargetedValidationDedupAndExcludeOverride(t *testing.T) {
	// 1. Validation errors
	if _, err := ScanTargeted(TargetedScanOptions{Paths: nil}); err == nil {
		t.Fatalf("expected error on empty Paths")
	}
	if _, err := ScanTargeted(TargetedScanOptions{Paths: []string{filepath.Join(t.TempDir(), "missing")}}); err == nil {
		t.Fatalf("expected error on nonexistent path")
	}
	filePath := filepath.Join(t.TempDir(), "single.txt")
	if err := os.WriteFile(filePath, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ScanTargeted(TargetedScanOptions{Paths: []string{filePath}}); err == nil {
		t.Fatalf("expected error when target path is a regular file")
	}

	// 2. Dedup + parent-child pruning + explicit target overrides self/ancestor exclude while keeping sub-excludes
	base := t.TempDir()
	rootA := filepath.Join(base, "rootA")
	childA := filepath.Join(rootA, "sub")
	skipSub := filepath.Join(rootA, "skip_me")
	for _, d := range []string{childA, skipSub} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	linkA := filepath.Join(base, "linkA")
	if err := os.Symlink(rootA, linkA); err != nil {
		t.Fatal(err)
	}

	buf := make([]byte, 8192)
	for i := range buf {
		buf[i] = byte(i % 239)
	}
	keepFile := filepath.Join(childA, "keep.bin")
	skipFile := filepath.Join(skipSub, "ignored.bin")
	if err := os.WriteFile(keepFile, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(skipFile, buf, 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := ScanTargeted(TargetedScanOptions{
		HomeDir: base,
		Paths:   []string{rootA, childA, linkA},
		ScanExcludes: []string{
			base,    // ancestor of rootA -> must be overridden for explicit target rootA
			rootA,   // equal to rootA -> must be overridden for explicit target rootA
			skipSub, // strictly inside rootA -> must still be excluded!
		},
		MinDirBytes:  1,
		MinFileBytes: 1,
		Threads:      2,
	})
	if err != nil {
		t.Fatalf("ScanTargeted failed: %v", err)
	}
	normRootA := normalizeScanPath(base, rootA)
	if len(res.Targets) != 1 || res.Targets[0] != normRootA {
		t.Fatalf("expected pruned single target %q, got %+v", normRootA, res.Targets)
	}
	if res.Result.TotalFiles != 1 {
		t.Fatalf("expected 1 file (keep.bin only, skip_me excluded, no double count), got %d", res.Result.TotalFiles)
	}
	if len(res.Result.LargeFiles) != 1 || filepath.Base(res.Result.LargeFiles[0].Path) != "keep.bin" {
		t.Fatalf("expected keep.bin in LargeFiles, got %+v", res.Result.LargeFiles)
	}
}

func TestScanTargetedRelativePathAbsDedupAndExclude(t *testing.T) {
	base := t.TempDir()
	subDir := filepath.Join(base, "sub")
	nestedDir := filepath.Join(subDir, "nested")
	skipDir := filepath.Join(subDir, "skip")
	for _, d := range []string{nestedDir, skipDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	buf := make([]byte, 4096)
	for i := range buf {
		buf[i] = byte(i % 251)
	}
	if err := os.WriteFile(filepath.Join(nestedDir, "keep.bin"), buf, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skipDir, "ignored.bin"), buf, 0o644); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(base); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(origWD) }()

	absNested := filepath.Join(base, "sub", "nested")
	absSkip := filepath.Join(base, "sub", "skip")

	res, err := ScanTargeted(TargetedScanOptions{
		HomeDir:      base,
		Paths:        []string{"./sub", absNested},
		ScanExcludes: []string{absSkip},
		MinDirBytes:  1,
		MinFileBytes: 1,
		Threads:      2,
	})
	if err != nil {
		t.Fatalf("ScanTargeted with relative path failed: %v", err)
	}

	wantRoot := normalizeScanPath(base, subDir)
	if !filepath.IsAbs(res.Targets[0]) || len(res.Targets) != 1 || res.Targets[0] != wantRoot {
		t.Fatalf("expected single absolute target %q after relative+absolute pruning, got %+v", wantRoot, res.Targets)
	}
	if res.Result.TotalFiles != 1 {
		t.Fatalf("expected 1 file (skip excluded via abs path, nested pruned without double count), got %d", res.Result.TotalFiles)
	}
	if len(res.Result.LargeFiles) != 1 || filepath.Base(res.Result.LargeFiles[0].Path) != "keep.bin" {
		t.Fatalf("expected keep.bin in LargeFiles, got %+v", res.Result.LargeFiles)
	}
}

func TestAPFSDataVolumeAutoExcludedOnBroadRoots(t *testing.T) {
	home := "/Users/alice"

	// 1. buildMacOSTargets with "/" in ScanIncludes must inject /System/Volumes/Data into excludes
	macTargets := buildMacOSTargets(home, SystemScanOptions{
		HomeDir:      home,
		ScanIncludes: []string{"/"},
	})
	if len(macTargets) != 1 || macTargets[0].path != "/" {
		t.Fatalf("expected single '/' target when '/' included, got %+v", macTargets)
	}
	foundDataExcl := false
	for _, ex := range macTargets[0].excludes {
		if ex == apfsDataVolumePath {
			foundDataExcl = true
			break
		}
	}
	if !foundDataExcl {
		t.Fatalf("expected %q auto-excluded when scanning '/', got excludes=%+v", apfsDataVolumePath, macTargets[0].excludes)
	}

	// 2. buildTargetedScanTargets: "/" and "/System/Volumes" exclude /System/Volumes/Data,
	//    but explicit "/System/Volumes/Data" does NOT exclude itself.
	targeted := buildTargetedScanTargets([]string{"/", "/System/Volumes", apfsDataVolumePath}, nil)
	hasExcl := func(list []string, target string) bool {
		for _, item := range list {
			if item == target {
				return true
			}
		}
		return false
	}
	if !hasExcl(targeted[0].excludes, apfsDataVolumePath) {
		t.Fatalf("expected '/' targeted scan to auto-exclude %q, got %+v", apfsDataVolumePath, targeted[0].excludes)
	}
	if !hasExcl(targeted[1].excludes, apfsDataVolumePath) {
		t.Fatalf("expected '/System/Volumes' targeted scan to auto-exclude %q, got %+v", apfsDataVolumePath, targeted[1].excludes)
	}
	if hasExcl(targeted[2].excludes, apfsDataVolumePath) {
		t.Fatalf("expected explicit %q targeted scan NOT to exclude itself, got %+v", apfsDataVolumePath, targeted[2].excludes)
	}
}

func TestMergeHomeLibraryStatsOnlyWhenSplit(t *testing.T) {
	home := "/Users/alice"
	homeLib := filepath.Join(home, "Library")

	// Case A: scan_include contains /Users -> ~ and ~/Library are pruned; /Users single-pass already includes ~/Library.
	targetsWithUsers := buildMacOSTargets(home, SystemScanOptions{
		HomeDir:      home,
		ScanIncludes: []string{"/Users"},
	})
	mergedWithUsers := &ScanResult{
		Dirs: []DirEntry{
			{Path: home, Phys: 10 << 30, App: 10 << 30, Files: 100},
			{Path: homeLib, Phys: 4 << 30, App: 4 << 30, Files: 40},
		},
	}
	mergeHomeLibraryStats(mergedWithUsers, targetsWithUsers, home, homeLib)
	for _, d := range mergedWithUsers.Dirs {
		if d.Path == home && d.Phys != 10<<30 {
			t.Fatalf("expected home Phys to stay 10GiB (no double-add) when /Users included, got %d", d.Phys)
		}
	}

	// Case B: default split targets (~ excluding ~/Library + ~/Library) -> must add ~/Library into ~.
	defaultTargets := buildMacOSTargets(home, SystemScanOptions{HomeDir: home})
	mergedSplit := &ScanResult{
		Dirs: []DirEntry{
			{Path: home, Phys: 6 << 30, App: 6 << 30, Files: 60},
			{Path: homeLib, Phys: 4 << 30, App: 4 << 30, Files: 40},
		},
	}
	mergeHomeLibraryStats(mergedSplit, defaultTargets, home, homeLib)
	for _, d := range mergedSplit.Dirs {
		if d.Path == home && (d.Phys != 10<<30 || d.Files != 100) {
			t.Fatalf("expected split home Phys to merge to 10GiB/100 files, got %+v", d)
		}
	}
}
