package snapshot

import (
	"testing"

	"github.com/northsea4/disklens/internal/scanner"
)

func TestMultiSnapshotSavePruneAndDiff(t *testing.T) {
	dir := t.TempDir()
	s1 := &Snapshot{
		ID:        "2026-12-01T10-00-00",
		CreatedAt: "2026-12-01T10:00:00Z",
		Scan: scanner.ScanResult{
			TotalPhys: 10 << 30,
			Dirs: []scanner.DirEntry{
				{Path: "/Users/a/.npm", Phys: 2 << 30},
				{Path: "/Users/a/dev/db", Phys: 8 << 30},
			},
		},
	}
	s2 := &Snapshot{
		ID:        "2026-12-06T10-00-00",
		CreatedAt: "2026-12-06T10:00:00Z",
		Scan: scanner.ScanResult{
			TotalPhys: 15 << 30,
			Dirs: []scanner.DirEntry{
				{Path: "/Users/a/.npm", Phys: 5 << 30},
				{Path: "/Users/a/dev/db", Phys: 10 << 30},
			},
		},
	}
	if _, err := Save(dir, s1, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(dir, s2, 5); err != nil {
		t.Fatal(err)
	}

	latest, prev, files, err := LoadLatestTwo(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || latest.ID != s2.ID || prev.ID != s1.ID {
		t.Fatalf("unexpected latest/prev: latest=%v prev=%v", latest, prev)
	}
	deltas := ComputeDirDeltas(prev, latest)
	if deltas["/Users/a/.npm"] != 3<<30 {
		t.Fatalf("expected +3GiB delta for .npm, got %d", deltas["/Users/a/.npm"])
	}
	if deltas["/Users/a/dev/db"] != 2<<30 {
		t.Fatalf("expected +2GiB delta for db, got %d", deltas["/Users/a/dev/db"])
	}
}

func TestComputeDirDeltasIncludesLargeFiles(t *testing.T) {
	prev := &Snapshot{
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: "/Users/a/Downloads", Phys: 5 << 30},
			},
			LargeFiles: []scanner.FileEntry{
				{Path: "/Users/a/Downloads/vm.img", Phys: 2 << 30},
			},
		},
	}
	curr := &Snapshot{
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: "/Users/a/Downloads", Phys: 10 << 30},
			},
			LargeFiles: []scanner.FileEntry{
				{Path: "/Users/a/Downloads/vm.img", Phys: 6 << 30},
				{Path: "/private/tmp/new-dump.bin", Phys: 3 << 30},
			},
		},
	}

	deltas := ComputeDirDeltas(prev, curr)
	if deltas["/Users/a/Downloads"] != 5<<30 {
		t.Fatalf("expected dir delta +5GiB, got %d", deltas["/Users/a/Downloads"])
	}
	if deltas["/Users/a/Downloads/vm.img"] != 4<<30 {
		t.Fatalf("expected existing large file delta +4GiB, got %d", deltas["/Users/a/Downloads/vm.img"])
	}
	if deltas["/private/tmp/new-dump.bin"] != 3<<30 {
		t.Fatalf("expected new large file delta +3GiB, got %d", deltas["/private/tmp/new-dump.bin"])
	}
}
