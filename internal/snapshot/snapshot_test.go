package snapshot

import (
	"errors"
	"strings"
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

func TestIndependentQuotaPruningAndAutoIDCollision(t *testing.T) {
	dir := t.TempDir()

	// Save 3 full snapshots with maxKeep=2
	for _, ts := range []struct{ id, created string }{
		{"2026-12-01T10-00-00", "2026-12-01T10:00:00Z"},
		{"2026-12-02T10-00-00", "2026-12-02T10:00:00Z"},
		{"2026-12-03T10-00-00", "2026-12-03T10:00:00Z"},
	} {
		if _, err := Save(dir, &Snapshot{
			ID:        ts.id,
			CreatedAt: ts.created,
			Scope:     ScopeFull,
			Scan:      scanner.ScanResult{TotalPhys: 1 << 30},
		}, 2); err != nil {
			t.Fatal(err)
		}
	}

	// Save 3 targeted snapshots with maxKeep=2 — must NOT evict full snapshots!
	for _, ts := range []struct{ id, created string }{
		{"2026-12-04T10-00-00-targeted", "2026-12-04T10:00:00Z"},
		{"2026-12-05T10-00-00-targeted", "2026-12-05T10:00:00Z"},
		{"2026-12-06T10-00-00-targeted", "2026-12-06T10:00:00Z"},
	} {
		if _, err := Save(dir, &Snapshot{
			ID:        ts.id,
			CreatedAt: ts.created,
			Scope:     ScopeTargeted,
			Targets:   []string{"/private/tmp/work"},
			Scan:      scanner.ScanResult{TotalPhys: 2 << 30},
		}, 2); err != nil {
			t.Fatal(err)
		}
	}

	metas, err := ListMetas(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(metas) != 4 {
		t.Fatalf("expected 4 total snapshots (2 full + 2 targeted), got %d: %+v", len(metas), metas)
	}
	var fullIDs, targetedIDs []string
	for _, m := range metas {
		if m.Scope == ScopeFull {
			fullIDs = append(fullIDs, m.ID)
		} else if m.Scope == ScopeTargeted {
			targetedIDs = append(targetedIDs, m.ID)
		} else {
			t.Fatalf("unexpected scope %q", m.Scope)
		}
	}
	if len(fullIDs) != 2 || fullIDs[0] != "2026-12-03T10-00-00" || fullIDs[1] != "2026-12-02T10-00-00" {
		t.Fatalf("unexpected remaining full snapshots: %v", fullIDs)
	}
	if len(targetedIDs) != 2 || targetedIDs[0] != "2026-12-06T10-00-00-targeted" || targetedIDs[1] != "2026-12-05T10-00-00-targeted" {
		t.Fatalf("unexpected remaining targeted snapshots: %v", targetedIDs)
	}

	// LoadLatest returns newest across all scopes (targeted)
	latest, err := LoadLatest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if latest.ID != "2026-12-06T10-00-00-targeted" || latest.EffectiveScope() != ScopeTargeted {
		t.Fatalf("expected LoadLatest to return newest targeted snapshot, got %+v", latest)
	}

	// LoadLatestFull / LoadLatestTwo returns only full snapshots
	fullLatest, fullPrev, fullFiles, err := LoadLatestFull(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fullLatest.ID != "2026-12-03T10-00-00" || fullPrev == nil || fullPrev.ID != "2026-12-02T10-00-00" || len(fullFiles) != 2 {
		t.Fatalf("unexpected LoadLatestFull: latest=%v prev=%v files=%d", fullLatest, fullPrev, len(fullFiles))
	}

	// Same-second auto ID collision appends -2 / -3
	dir2 := t.TempDir()
	sA := &Snapshot{Scope: ScopeTargeted, Targets: []string{"/private/tmp"}}
	sB := &Snapshot{Scope: ScopeTargeted, Targets: []string{"/private/tmp"}}
	sC := &Snapshot{Scope: ScopeTargeted, Targets: []string{"/private/tmp"}}
	if _, err := Save(dir2, sA, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(dir2, sB, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := Save(dir2, sC, 10); err != nil {
		t.Fatal(err)
	}
	if sA.ID == sB.ID || sB.ID == sC.ID || sA.ID == sC.ID {
		t.Fatalf("same-second auto IDs collided: %q, %q, %q", sA.ID, sB.ID, sC.ID)
	}
	if !strings.Contains(sA.ID, "-targeted") || !strings.Contains(sB.ID, "-targeted") {
		t.Fatalf("targeted auto IDs must contain -targeted: %q, %q", sA.ID, sB.ID)
	}
}

func TestLoadByIDValidationAndLoadPreviousForSameTargets(t *testing.T) {
	dir := t.TempDir()

	// Reject path traversal & illegal IDs
	for _, bad := range []string{"", " ", "../secret", "a/b", `a\b`, ".hidden", "snap..id", "bad id"} {
		if _, err := LoadByID(dir, bad); !errors.Is(err, ErrInvalidSnapshotID) {
			t.Fatalf("expected ErrInvalidSnapshotID for %q, got %v", bad, err)
		}
	}
	if _, err := LoadByID(dir, "2026-12-01T10-00-00"); !errors.Is(err, ErrSnapshotNotFound) {
		t.Fatalf("expected ErrSnapshotNotFound for missing valid ID, got %v", err)
	}

	// Save interleaved full & targeted snapshots (same targets in different order + different target)
	snaps := []*Snapshot{
		{ID: "2026-12-01T10-00-00", CreatedAt: "2026-12-01T10:00:00Z", Scope: ""}, // legacy empty -> full
		{ID: "2026-12-02T10-00-00-targeted", CreatedAt: "2026-12-02T10:00:00Z", Scope: ScopeTargeted, Targets: []string{"/b", "/a/"}},
		{ID: "2026-12-03T10-00-00-targeted", CreatedAt: "2026-12-03T10:00:00Z", Scope: ScopeTargeted, Targets: []string{"/other"}},
		{ID: "2026-12-04T10-00-00", CreatedAt: "2026-12-04T10:00:00Z", Scope: ScopeFull},
		{ID: "2026-12-05T10-00-00-targeted", CreatedAt: "2026-12-05T10:00:00Z", Scope: ScopeTargeted, Targets: []string{"/a", "/b"}},
	}
	for _, s := range snaps {
		if _, err := Save(dir, s, 20); err != nil {
			t.Fatal(err)
		}
	}

	// LoadByID succeeds for valid ID
	loaded, err := LoadByID(dir, "2026-12-05T10-00-00-targeted")
	if err != nil || loaded.ID != "2026-12-05T10-00-00-targeted" {
		t.Fatalf("LoadByID failed: snap=%v err=%v", loaded, err)
	}

	// Targeted previous matches normalized sorted target set (/a, /b) and skips /other and full
	prevT, err := LoadPreviousFor(dir, loaded)
	if err != nil {
		t.Fatal(err)
	}
	if prevT == nil || prevT.ID != "2026-12-02T10-00-00-targeted" {
		t.Fatalf("expected previous targeted with same targets (2026-12-02), got %+v", prevT)
	}

	// Targeted with unique target (/other) has no previous
	otherSnap, err := LoadByID(dir, "2026-12-03T10-00-00-targeted")
	if err != nil {
		t.Fatal(err)
	}
	prevOther, err := LoadPreviousFor(dir, otherSnap)
	if err != nil || prevOther != nil {
		t.Fatalf("expected nil previous for unique targeted snapshot, got snap=%v err=%v", prevOther, err)
	}

	// Full previous matches legacy full snapshot and skips targeted
	fullSnap, err := LoadByID(dir, "2026-12-04T10-00-00")
	if err != nil {
		t.Fatal(err)
	}
	prevFull, err := LoadPreviousFor(dir, fullSnap)
	if err != nil {
		t.Fatal(err)
	}
	if prevFull == nil || prevFull.ID != "2026-12-01T10-00-00" {
		t.Fatalf("expected previous full (2026-12-01), got %+v", prevFull)
	}
}
