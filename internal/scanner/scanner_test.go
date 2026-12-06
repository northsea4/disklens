package scanner

import (
	"os"
	"path/filepath"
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
