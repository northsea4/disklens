package dossier

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/northsea4/disklens/internal/config"
	"github.com/northsea4/disklens/internal/macos"
	"github.com/northsea4/disklens/internal/rules"
	"github.com/northsea4/disklens/internal/scanner"
	"github.com/northsea4/disklens/internal/snapshot"
)

func TestSaveFindingsRefusesCorruptedFile(t *testing.T) {
	dataDir := t.TempDir()
	p := FindingsPath(dataDir)
	corrupt := []byte("{not valid json")
	if err := os.WriteFile(p, corrupt, 0o644); err != nil {
		t.Fatal(err)
	}

	err := SaveFindings(dataDir, []Finding{
		{
			Path:  "~/dev/example-db/data",
			Title: "Example Local DB Data",
		},
	})
	if err == nil {
		t.Fatalf("expected SaveFindings to fail on corrupted findings.json")
	}

	got, readErr := os.ReadFile(p)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != string(corrupt) {
		t.Fatalf("expected corrupted findings.json to stay untouched, got %q", string(got))
	}
}

func TestSaveFindingsMergesCleanly(t *testing.T) {
	dataDir := t.TempDir()
	if err := SaveFindings(dataDir, []Finding{
		{Path: "~/dev/a", Title: "A", Risk: "review"},
	}); err != nil {
		t.Fatalf("initial SaveFindings failed: %v", err)
	}
	if err := SaveFindings(dataDir, []Finding{
		{Path: "~/dev/b", Title: "B", Risk: "safe"},
	}); err != nil {
		t.Fatalf("second SaveFindings failed: %v", err)
	}
	loaded, err := LoadFindings(dataDir)
	if err != nil {
		t.Fatalf("LoadFindings failed: %v", err)
	}
	if len(loaded) != 2 || loaded["~/dev/a"].Title != "A" || loaded["~/dev/b"].Title != "B" {
		t.Fatalf("unexpected merged findings: %+v", loaded)
	}
}

func TestMergeFindingsIgnoreWatchdogAndSort(t *testing.T) {
	home := "/Users/alice"
	dbPath := filepath.Join(home, "dev/example-db/data")
	smallCachePath := filepath.Join(home, "dev/small/cache")
	unignoredPath := filepath.Join(home, "dev/big/data")
	orphanPath := filepath.Join(home, "Library/Application Support/OldOrphan")

	snap := &snapshot.Snapshot{
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: dbPath, Phys: 28 << 30, Files: 420, MTime: 1700000000},
				{Path: smallCachePath, Phys: 1 << 30, Files: 50, MTime: 1700000000},
				{Path: unignoredPath, Phys: 15 << 30, Files: 900, MTime: 1700000000},
				{Path: orphanPath, Phys: 5 << 30, Files: 80, MTime: 1700000000},
			},
		},
	}
	deltas := map[string]int64{
		dbPath:         4 << 30,
		smallCachePath: 100 << 20,
		unignoredPath:  2 << 30,
		orphanPath:     0,
	}

	cfg := config.DefaultConfig()
	if err := cfg.AddIgnore(config.IgnoreRule{
		Match:        "~/dev/example-db/data",
		Type:         config.MatchExact,
		Reason:       "local dev db",
		WarnAboveGB:  25,
		WarnGrowthGB: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddIgnore(config.IgnoreRule{
		Match:  "~/dev/**/cache",
		Type:   config.MatchGlob,
		Reason: "ignored glob cache",
	}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddIgnore(config.IgnoreRule{
		Match:  "~/Library/Application Support/OldOrphan",
		Type:   config.MatchExact,
		Reason: "keep old orphan",
	}); err != nil {
		t.Fatal(err)
	}

	baseItems := []rules.ReviewItem{
		{
			ID:             "builtin-small",
			RuleID:         "builtin-small",
			Source:         "builtin",
			Title:          "Builtin Small",
			DisplayPath:    "~/Library/Caches/Small",
			Paths:          []string{"~/Library/Caches/Small"},
			PhysBytes:      2 << 30,
			ReDownloadCost: "zero",
			Risk:           "safe",
			ActionMode:     "trash",
			DefaultAction:  "trash",
		},
		{
			ID:             "orphan-application_support-oldorphan",
			RuleID:         "suspected-orphan",
			Source:         "orphan",
			Title:          "疑似卸载残留: OldOrphan",
			DisplayPath:    "~/Library/Application Support/OldOrphan",
			Paths:          []string{"~/Library/Application Support/OldOrphan"},
			PhysBytes:      5 << 30,
			ReDownloadCost: "zero",
			Risk:           "review",
			ActionMode:     "backup_recommended",
			DefaultAction:  "keep",
		},
	}

	cached := map[string]Finding{
		"~/dev/example-db/data": {
			Path:              "~/dev/example-db/data",
			Title:             "Local MySQL Database",
			Category:          "本地数据库",
			Risk:              "backup",
			ReDownloadCost:    "irreplaceable",
			ActionMode:        "backup_recommended",
			RecommendedAction: "keep",
			Explain:           "Local MySQL data files",
		},
		"~/dev/small/cache": {
			Path:              "~/dev/small/cache",
			Title:             "Small Cache",
			Category:          "缓存",
			Risk:              "safe",
			ReDownloadCost:    "zero",
			ActionMode:        "trash",
			RecommendedAction: "trash",
			Explain:           "Cache",
		},
		"~/dev/big/data": {
			Path:              "~/dev/big/data",
			Title:             "Big Dataset",
			Category:          "数据",
			Risk:              "review",
			ReDownloadCost:    "high",
			ActionMode:        "backup_recommended",
			RecommendedAction: "keep",
			Explain:           "Dataset",
		},
		"~/Library/Application Support/OldOrphan": {
			Path:              "~/Library/Application Support/OldOrphan",
			Title:             "OldOrphan App Data",
			Category:          "应用残留",
			Risk:              "review",
			ReDownloadCost:    "low",
			ActionMode:        "trash",
			RecommendedAction: "trash",
			Explain:           "Verified orphan app data",
		},
	}

	got := MergeFindings(baseItems, snap, deltas, cfg, cached)
	if len(got) != 5 {
		t.Fatalf("expected 5 merged items, got %d", len(got))
	}

	// Verify descending PhysBytes order: 28G -> 15G -> 5G -> 2G -> 1G
	for i := 1; i < len(got); i++ {
		if got[i-1].PhysBytes < got[i].PhysBytes {
			t.Fatalf("items not sorted descending by PhysBytes at index %d: %d < %d", i, got[i-1].PhysBytes, got[i].PhysBytes)
		}
	}

	byPath := make(map[string]rules.ReviewItem, len(got))
	for _, it := range got {
		byPath[it.DisplayPath] = it
	}

	dbItem := byPath["~/dev/example-db/data"]
	if !dbItem.Ignored || dbItem.IgnoreRule != "~/dev/example-db/data" || dbItem.IgnoreReason != "local dev db" || dbItem.WakeReason == "" {
		t.Fatalf("expected example-db to be ignored with bloat watchdog wake reason, got %+v", dbItem)
	}

	sc := byPath["~/dev/small/cache"]
	if !sc.Ignored || sc.IgnoreRule != "~/dev/**/cache" || sc.WakeReason != "" {
		t.Fatalf("expected glob ignored item without wake reason, got %+v", sc)
	}

	orphan := byPath["~/Library/Application Support/OldOrphan"]
	if orphan.Source != "agent" || orphan.Title != "OldOrphan App Data" || !orphan.Ignored || orphan.IgnoreRule != "~/Library/Application Support/OldOrphan" {
		t.Fatalf("expected overwritten orphan to be agent and ignored, got %+v", orphan)
	}

	big := byPath["~/dev/big/data"]
	if big.Ignored {
		t.Fatalf("expected ~/dev/big/data not to be ignored, got %+v", big)
	}
}

func TestRedactUsernamePreservesStandardFolders(t *testing.T) {
	if got := redactUsername("/Users/dev", "~/dev/my-device/cache"); got != "~/dev/my-device/cache" {
		t.Fatalf("unexpected redaction when username is dev: %q", got)
	}
	if got := redactUsername("/Users/alice", "~/work/alice/alice-notes"); got != "~/work/<user>/alice-notes" {
		t.Fatalf("expected exact path segment redaction without substring corruption, got %q", got)
	}

	// MergeFindings must still resolve <user>-redacted path back to snapshot directory
	home := "/Users/alice"
	target := filepath.Join(home, "work/alice/cache")
	snap := &snapshot.Snapshot{
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{{Path: target, Phys: 2 << 30, Files: 10}},
		},
	}
	gotItems := MergeFindings(nil, snap, map[string]int64{}, config.DefaultConfig(), map[string]Finding{
		"~/work/<user>/cache": {Path: "~/work/<user>/cache", Title: "Work Cache", Risk: "review", ReDownloadCost: "low", ActionMode: "trash", RecommendedAction: "keep", Explain: "x"},
	})
	if len(gotItems) != 1 || gotItems[0].DisplayPath != "~/work/alice/cache" {
		t.Fatalf("expected MergeFindings to resolve <user> back to ~/work/alice/cache, got %+v", gotItems)
	}
}
