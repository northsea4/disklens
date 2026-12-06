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
		if strings.HasPrefix(m, "Warning:") {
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
