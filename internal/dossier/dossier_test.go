package dossier

import (
	"os"
	"path/filepath"
	"strings"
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

func TestBuildDossierIncludesStandaloneLargeFilesAndPrivateTmp(t *testing.T) {
	home := "/Users/alice"
	snap := &snapshot.Snapshot{
		ID: "snap-1",
		System: macos.SystemContext{
			HomeDir: home,
			InstalledApps: []macos.InstalledApp{
				{Name: "Docker", BundleID: "com.docker.docker"},
			},
		},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: "/private/tmp", Phys: 10 << 30, Files: 50, MTime: 1700000000},
				{Path: "/private/tmp/build-dir", Phys: 3 << 30, Files: 40, MTime: 1700000000},
			},
			LargeFiles: []scanner.FileEntry{
				{Path: "/private/tmp/huge-dump.bin", Phys: 6 << 30, MTime: 1700000000},
				{Path: filepath.Join(home, "Downloads/Docker-installer.dmg"), Phys: 4 << 30, MTime: 1700000000},
				{Path: filepath.Join(home, "Library/Caches/CoveredApp/big.bin"), Phys: 5 << 30, MTime: 1700000000},
				{Path: filepath.Join(home, "Downloads/cached-file.iso"), Phys: 7 << 30, MTime: 1700000000},
				{Path: filepath.Join(home, "a/b/c/deep.bin"), Phys: 8 << 30, MTime: 1700000000},
			},
		},
	}

	covered := map[string]bool{
		filepath.Join(home, "Library/Caches/CoveredApp"): true,
	}
	cached := map[string]Finding{
		"~/Downloads/cached-file.iso": {Path: "~/Downloads/cached-file.iso", Title: "Already Cached"},
	}

	d := BuildDossier(snap, map[string]int64{}, covered, cached, 10, 200<<20, true)
	if !strings.Contains(d.Instructions, "file") {
		t.Fatalf("expected Instructions to mention standalone files, got %q", d.Instructions)
	}
	if len(d.Suspects) != 3 {
		t.Fatalf("expected 3 suspects (huge-dump.bin, Docker-installer.dmg, build-dir), got %d: %+v", len(d.Suspects), d.Suspects)
	}

	// Verify descending Phys order: 6G file -> 4G file -> 3G dir
	if d.Suspects[0].Path != "/private/tmp/huge-dump.bin" || d.Suspects[0].EntryType != "file" || d.Suspects[0].Files != 1 {
		t.Fatalf("unexpected suspect[0]: %+v", d.Suspects[0])
	}
	if d.Suspects[0].TopChildren == nil || len(d.Suspects[0].TopChildren) != 0 || d.Suspects[0].SuspectedOrphan {
		t.Fatalf("expected standalone file suspect to have empty non-nil TopChildren and SuspectedOrphan=false, got %+v", d.Suspects[0])
	}

	if d.Suspects[1].Path != "~/Downloads/Docker-installer.dmg" || d.Suspects[1].EntryType != "file" || len(d.Suspects[1].MatchedAppsHint) == 0 {
		t.Fatalf("expected Docker-installer.dmg matched with Docker app hint, got %+v", d.Suspects[1])
	}

	if d.Suspects[2].Path != "/private/tmp/build-dir" || d.Suspects[2].EntryType != "dir" {
		t.Fatalf("expected /private/tmp/build-dir as dir suspect, got %+v", d.Suspects[2])
	}
}

func TestMergeFindingsSingleFileAndIgnore(t *testing.T) {
	home := "/Users/alice"
	tmpFile := "/private/tmp/huge-dump.bin"
	redactedFile := filepath.Join(home, "Downloads/alice/archive.dmg")

	snap := &snapshot.Snapshot{
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			LargeFiles: []scanner.FileEntry{
				{Path: tmpFile, Phys: 6 << 30, MTime: 1700000000},
				{Path: redactedFile, Phys: 3 << 30, MTime: 1700000000},
			},
		},
	}
	deltas := map[string]int64{
		tmpFile:      2 << 30,
		redactedFile: 1 << 30,
	}

	cfg := config.DefaultConfig()
	if err := cfg.AddIgnore(config.IgnoreRule{
		Match:  "/private/tmp/huge-dump.bin",
		Type:   config.MatchExact,
		Reason: "keep temporary dump",
	}); err != nil {
		t.Fatal(err)
	}

	cached := map[string]Finding{
		"/private/tmp/huge-dump.bin": {
			Path:              "/private/tmp/huge-dump.bin",
			Title:             "Temporary Huge Dump",
			Category:          "临时文件",
			Risk:              "safe",
			ReDownloadCost:    "zero",
			ActionMode:        "trash",
			RecommendedAction: "trash",
			Explain:           "Temp dump file",
		},
		"~/Downloads/<user>/archive.dmg": {
			Path:              "~/Downloads/<user>/archive.dmg",
			Title:             "User Archive DMG",
			Category:          "安装包",
			Risk:              "review",
			ReDownloadCost:    "low",
			ActionMode:        "trash",
			RecommendedAction: "keep",
			Explain:           "Installer image",
		},
	}

	items := MergeFindings(nil, snap, deltas, cfg, cached)
	if len(items) != 2 {
		t.Fatalf("expected 2 merged single-file items, got %d: %+v", len(items), items)
	}
	if items[0].DisplayPath != "/private/tmp/huge-dump.bin" || items[0].PhysBytes != 6<<30 || items[0].Files != 1 || items[0].DeltaBytes != 2<<30 || !items[0].Ignored {
		t.Fatalf("unexpected merged tmpFile item: %+v", items[0])
	}
	if items[1].DisplayPath != "~/Downloads/alice/archive.dmg" || items[1].PhysBytes != 3<<30 || items[1].Files != 1 || items[1].DeltaBytes != 1<<30 || items[1].Ignored {
		t.Fatalf("unexpected merged redactedFile item: %+v", items[1])
	}
}

func TestMergeFindingsDeduplicatesMultiAliasesAndTmpSymlink(t *testing.T) {
	home := "/Users/alice"
	downloadsFile := filepath.Join(home, "Downloads/big.iso")
	workDir := filepath.Join(home, "work/alice/cache")
	tmpFile := "/private/tmp/huge-dump.bin"

	snap := &snapshot.Snapshot{
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: workDir, Phys: 4 << 30, Files: 20, MTime: 1700000000},
			},
			LargeFiles: []scanner.FileEntry{
				{Path: downloadsFile, Phys: 5 << 30, MTime: 1700000000},
				{Path: tmpFile, Phys: 3 << 30, MTime: 1700000000},
			},
		},
	}

	// findings.json containing multiple path variants for the same entries + /tmp symlink alias
	cached := map[string]Finding{
		"~/Downloads/big.iso": {
			Path: "~/Downloads/big.iso", Title: "Big ISO (tilde)", Risk: "safe", ReDownloadCost: "low", ActionMode: "trash", RecommendedAction: "trash", Explain: "iso",
		},
		downloadsFile: {
			Path: downloadsFile, Title: "Big ISO (abs)", Risk: "safe", ReDownloadCost: "low", ActionMode: "trash", RecommendedAction: "trash", Explain: "iso abs",
		},
		"~/work/<user>/cache": {
			Path: "~/work/<user>/cache", Title: "Work Cache (redacted)", Risk: "review", ReDownloadCost: "low", ActionMode: "trash", RecommendedAction: "keep", Explain: "cache",
		},
		"~/work/alice/cache": {
			Path: "~/work/alice/cache", Title: "Work Cache (plain)", Risk: "review", ReDownloadCost: "low", ActionMode: "trash", RecommendedAction: "keep", Explain: "cache plain",
		},
		"/tmp/huge-dump.bin": {
			Path: "/tmp/huge-dump.bin", Title: "Tmp Dump (alias)", Risk: "safe", ReDownloadCost: "zero", ActionMode: "trash", RecommendedAction: "trash", Explain: "tmp",
		},
		"/private/tmp/huge-dump.bin": {
			Path: "/private/tmp/huge-dump.bin", Title: "Tmp Dump (canonical)", Risk: "safe", ReDownloadCost: "zero", ActionMode: "trash", RecommendedAction: "trash", Explain: "private tmp",
		},
	}

	items := MergeFindings(nil, snap, map[string]int64{}, config.DefaultConfig(), cached)
	if len(items) != 3 {
		t.Fatalf("expected exactly 3 deduplicated items, got %d: %+v", len(items), items)
	}
	seenIDs := make(map[string]bool, len(items))
	for _, it := range items {
		if seenIDs[it.ID] {
			t.Fatalf("duplicate ReviewItem.ID generated: %s", it.ID)
		}
		seenIDs[it.ID] = true
	}

	// Also test /tmp/huge-dump.bin alone (without /private/tmp entry) resolves cleanly in both MergeFindings and BuildDossier
	onlyTmpAlias := map[string]Finding{
		"/tmp/huge-dump.bin": cached["/tmp/huge-dump.bin"],
	}
	itemsAlias := MergeFindings(nil, snap, map[string]int64{}, config.DefaultConfig(), onlyTmpAlias)
	if len(itemsAlias) != 1 || itemsAlias[0].DisplayPath != "/private/tmp/huge-dump.bin" {
		t.Fatalf("expected /tmp/huge-dump.bin to resolve to /private/tmp/huge-dump.bin, got %+v", itemsAlias)
	}

	d := BuildDossier(snap, map[string]int64{}, nil, onlyTmpAlias, 10, 200<<20, false)
	for _, s := range d.Suspects {
		if s.Path == "/private/tmp/huge-dump.bin" {
			t.Fatalf("expected /private/tmp/huge-dump.bin to be filtered as cached via /tmp/huge-dump.bin alias")
		}
	}
}

func TestBuildDossierExtraRootsIncludeCustomScanInclude(t *testing.T) {
	home := "/Users/alice"
	snap := &snapshot.Snapshot{
		ID:     "snap-extra",
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: "/Volumes/Data", Phys: 20 << 30, Files: 200, MTime: 1700000000},
				{Path: "/Volumes/Data/models", Phys: 8 << 30, Files: 15, MTime: 1700000000},
			},
			LargeFiles: []scanner.FileEntry{
				{Path: "/Volumes/Data/weights.gguf", Phys: 5 << 30, MTime: 1700000000},
			},
		},
	}

	// Without extraRoots, /Volumes/Data children are not actionable
	dWithout := BuildDossier(snap, map[string]int64{}, nil, nil, 10, 200<<20, false)
	if len(dWithout.Suspects) != 0 {
		t.Fatalf("expected 0 suspects without extraRoots, got %+v", dWithout.Suspects)
	}

	// With extraRoots ("/Volumes/Data"), root itself is skipped while its direct child dir and file enter dossier
	dWith := BuildDossier(snap, map[string]int64{}, nil, nil, 10, 200<<20, false, "/Volumes/Data")
	if len(dWith.Suspects) != 2 {
		t.Fatalf("expected 2 suspects under extraRoot /Volumes/Data, got %d: %+v", len(dWith.Suspects), dWith.Suspects)
	}
	if dWith.Suspects[0].Path != "/Volumes/Data/models" || dWith.Suspects[0].EntryType != "dir" {
		t.Fatalf("unexpected suspect[0]: %+v", dWith.Suspects[0])
	}
	if dWith.Suspects[1].Path != "/Volumes/Data/weights.gguf" || dWith.Suspects[1].EntryType != "file" {
		t.Fatalf("unexpected suspect[1]: %+v", dWith.Suspects[1])
	}
}

func TestMergeFindingsAndBuildDossierUnderVarFoldersHome(t *testing.T) {
	home := "/var/folders/xx/yy/T/TestHome"
	isoPath := filepath.Join(home, "Downloads/ubuntu-24.04.iso")
	snap := &snapshot.Snapshot{
		ID:     "snap-var-home",
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			LargeFiles: []scanner.FileEntry{
				{Path: isoPath, Phys: 4 << 30, MTime: 1700000000},
			},
		},
	}
	deltas := map[string]int64{
		isoPath: 1 << 30,
	}
	cached := map[string]Finding{
		"~/Downloads/ubuntu-24.04.iso": {
			Path:              "~/Downloads/ubuntu-24.04.iso",
			Title:             "Ubuntu ISO",
			Category:          "安装包",
			Risk:              "safe",
			ReDownloadCost:    "low",
			ActionMode:        "trash",
			RecommendedAction: "trash",
			Explain:           "OS installer ISO",
		},
	}

	items := MergeFindings(nil, snap, deltas, config.DefaultConfig(), cached)
	if len(items) != 1 {
		t.Fatalf("expected 1 merged item under /var/folders home, got %d: %+v", len(items), items)
	}
	if items[0].DisplayPath != "~/Downloads/ubuntu-24.04.iso" || items[0].PhysBytes != 4<<30 || items[0].DeltaBytes != 1<<30 {
		t.Fatalf("unexpected merged item under /var/folders home: %+v", items[0])
	}

	// BuildDossier must recognize the cached finding symmetrically
	d := BuildDossier(snap, deltas, nil, cached, 10, 200<<20, false)
	if len(d.Suspects) != 0 {
		t.Fatalf("expected cached file under /var/folders home to be filtered from dossier, got %+v", d.Suspects)
	}
}

func TestBuildDossierExcludesInstalledAppBundlesAndPreservesNonAppDirs(t *testing.T) {
	home := "/Users/alice"
	snap := &snapshot.Snapshot{
		ID:     "snap-apps",
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: "/Applications", Phys: 20 << 30, Files: 500, MTime: 1700000000},
				{Path: "/Applications/Xcode.app", Phys: 12 << 30, Files: 300, MTime: 1700000000},
				{Path: "/Applications/Utilities/CustomTool.app", Phys: 2 << 30, Files: 40, MTime: 1700000000},
				{Path: filepath.Join(home, "Applications/MyUserApp.app"), Phys: 1 << 30, Files: 20, MTime: 1700000000},
				{Path: "/Applications/LargeToolData", Phys: 3 << 30, Files: 80, MTime: 1700000000},
			},
		},
	}

	d := BuildDossier(snap, map[string]int64{}, nil, nil, 10, 200<<20, false, "/Applications/Utilities", "~/Applications")
	if len(d.Suspects) != 1 || d.Suspects[0].Path != "/Applications/LargeToolData" {
		t.Fatalf("expected only non-.app dir /Applications/LargeToolData in suspects, got %+v", d.Suspects)
	}
	for _, kw := range []string{"/Applications/*.app", "suppress_review", "file"} {
		if !strings.Contains(d.Instructions, kw) {
			t.Fatalf("expected Instructions to contain %q, got %q", kw, d.Instructions)
		}
	}
}

func TestBuildDossierOrphanDetectionSkipsSystemAndVendorSubdirs(t *testing.T) {
	home := "/Users/alice"
	citroVendor := filepath.Join(home, "Library/Application Support/Citro Labs")
	citroChild := filepath.Join(citroVendor, "ego lite")
	safariContainer := filepath.Join(home, "Library/Containers/com.apple.Safari")
	appleGroup := filepath.Join(home, "Library/Group Containers/group.com.apple.notes")
	ghostDir := filepath.Join(home, "Library/Application Support/UninstalledGhost")

	snap := &snapshot.Snapshot{
		ID: "snap-orphan",
		System: macos.SystemContext{
			HomeDir: home,
			InstalledApps: []macos.InstalledApp{
				{Name: "EgoLite", DisplayName: "ego lite", BundleID: "com.example.browser"},
			},
		},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: citroVendor, Phys: 1500 << 20, Files: 80, MTime: 1700000000},
				{Path: citroChild, Phys: 1400 << 20, Files: 75, MTime: 1700000000},
				{Path: safariContainer, Phys: 2 << 30, Files: 100, MTime: 1700000000},
				{Path: appleGroup, Phys: 1 << 30, Files: 60, MTime: 1700000000},
				{Path: ghostDir, Phys: 800 << 20, Files: 40, MTime: 1700000000},
			},
		},
	}

	d := BuildDossier(snap, map[string]int64{}, nil, nil, 10, 200<<20, false)
	byPath := make(map[string]Suspect, len(d.Suspects))
	for _, s := range d.Suspects {
		byPath[s.Path] = s
	}

	if s, ok := byPath["~/Library/Containers/com.apple.Safari"]; !ok || s.SuspectedOrphan {
		t.Fatalf("expected com.apple.Safari SuspectedOrphan=false, got %+v (ok=%v)", s, ok)
	}
	if s, ok := byPath["~/Library/Group Containers/group.com.apple.notes"]; !ok || s.SuspectedOrphan {
		t.Fatalf("expected group.com.apple.notes SuspectedOrphan=false, got %+v (ok=%v)", s, ok)
	}
	if s, ok := byPath["~/Library/Application Support/Citro Labs"]; !ok || s.SuspectedOrphan || len(s.MatchedAppsHint) == 0 {
		t.Fatalf("expected Citro Labs vendor dir matched via 1-level child ego lite with SuspectedOrphan=false, got %+v (ok=%v)", s, ok)
	}
	if s, ok := byPath["~/Library/Application Support/UninstalledGhost"]; !ok || !s.SuspectedOrphan {
		t.Fatalf("expected UninstalledGhost SuspectedOrphan=true, got %+v (ok=%v)", s, ok)
	}
}

func TestSuppressReviewCoversDossierAndHidesReviewCard(t *testing.T) {
	dataDir := t.TempDir()
	if err := SaveFindings(dataDir, []Finding{
		{
			Path:           "~/dev/local-toolchain/sdk",
			Title:          "Core SDK",
			Category:       "工具链",
			Risk:           "review",
			ReDownloadCost: "high",
			ActionMode:     "backup_recommended",
			Explain:        "Core toolchain, suppress from review board",
			SuppressReview: true,
		},
		{
			Path:           "~/Library/Application Support/VerifiedVendor",
			Title:          "Verified Vendor Data",
			Category:       "应用数据",
			Risk:           "review",
			ReDownloadCost: "high",
			ActionMode:     "backup_recommended",
			Explain:        "Active app vendor dir",
			SuppressReview: true,
		},
		{
			Path:              "~/dev/visible/cache",
			Title:             "Visible Cache",
			Category:          "缓存",
			Risk:              "safe",
			ReDownloadCost:    "zero",
			ActionMode:        "trash",
			RecommendedAction: "trash",
			Explain:           "Normal visible finding",
		},
	}); err != nil {
		t.Fatalf("SaveFindings failed: %v", err)
	}

	loaded, err := LoadFindings(dataDir)
	if err != nil {
		t.Fatalf("LoadFindings failed: %v", err)
	}
	if !loaded["~/dev/local-toolchain/sdk"].SuppressReview {
		t.Fatalf("expected SuppressReview=true to persist through SaveFindings/LoadFindings")
	}
	if loaded["~/dev/visible/cache"].SuppressReview {
		t.Fatalf("expected SuppressReview=false by default")
	}

	home := "/Users/alice"
	sdkPath := filepath.Join(home, "dev/local-toolchain/sdk")
	vendorPath := filepath.Join(home, "Library/Application Support/VerifiedVendor")
	visiblePath := filepath.Join(home, "dev/visible/cache")
	unexplainedPath := filepath.Join(home, "dev/other/unexplained")

	snap := &snapshot.Snapshot{
		ID:     "snap-suppress",
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: sdkPath, Phys: 4 << 30, Files: 200, MTime: 1700000000},
				{Path: vendorPath, Phys: 2 << 30, Files: 100, MTime: 1700000000},
				{Path: visiblePath, Phys: 1 << 30, Files: 50, MTime: 1700000000},
				{Path: unexplainedPath, Phys: 1500 << 20, Files: 60, MTime: 1700000000},
			},
			LargeFiles: []scanner.FileEntry{
				{Path: filepath.Join(sdkPath, "huge.bin"), Phys: 2 << 30, MTime: 1700000000},
			},
		},
	}

	// BuildDossier must treat suppressed findings as covered (not emitted again)
	d := BuildDossier(snap, map[string]int64{}, nil, loaded, 10, 200<<20, false)
	if len(d.Suspects) != 1 || d.Suspects[0].Path != "~/dev/other/unexplained" {
		t.Fatalf("expected only ~/dev/other/unexplained in dossier, got %+v", d.Suspects)
	}

	// MergeFindings must hide both standalone suppressed findings and suppressed orphan cards
	baseItems := []rules.ReviewItem{
		{
			ID:             "orphan-verified-vendor",
			RuleID:         "suspected-orphan",
			Source:         "orphan",
			Title:          "疑似卸载残留: VerifiedVendor",
			DisplayPath:    "~/Library/Application Support/VerifiedVendor",
			Paths:          []string{"~/Library/Application Support/VerifiedVendor"},
			PhysBytes:      2 << 30,
			ReDownloadCost: "high",
			Risk:           "review",
			ActionMode:     "backup_recommended",
			DefaultAction:  "keep",
		},
	}
	merged := MergeFindings(baseItems, snap, map[string]int64{}, config.DefaultConfig(), loaded)
	if len(merged) != 1 || merged[0].DisplayPath != "~/dev/visible/cache" {
		t.Fatalf("expected only ~/dev/visible/cache in ReviewItems (suppressed items hidden), got %+v", merged)
	}
}

func TestSuppressReviewAliasOrderIndependence(t *testing.T) {
	home := "/Users/alice"
	sdkPath := filepath.Join(home, "dev/local-toolchain/sdk")
	tmpFile := "/private/tmp/huge-dump.bin"
	workDir := filepath.Join(home, "work/alice/cache")
	vendorPath := filepath.Join(home, "Library/Application Support/VendorAlias")

	snap := &snapshot.Snapshot{
		ID:     "snap-alias-suppress",
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: sdkPath, Phys: 4 << 30, Files: 200, MTime: 1700000000},
				{Path: workDir, Phys: 3 << 30, Files: 100, MTime: 1700000000},
				{Path: vendorPath, Phys: 2 << 30, Files: 80, MTime: 1700000000},
			},
			LargeFiles: []scanner.FileEntry{
				{Path: tmpFile, Phys: 5 << 30, MTime: 1700000000},
			},
		},
	}

	makeBase := func() []rules.ReviewItem {
		return []rules.ReviewItem{
			{
				ID:             "orphan-vendor-alias",
				RuleID:         "suspected-orphan",
				Source:         "orphan",
				Title:          "疑似卸载残留: VendorAlias",
				DisplayPath:    "~/Library/Application Support/VendorAlias",
				Paths:          []string{"~/Library/Application Support/VendorAlias"},
				PhysBytes:      2 << 30,
				ReDownloadCost: "high",
				Risk:           "review",
				ActionMode:     "backup_recommended",
				DefaultAction:  "keep",
			},
		}
	}

	// Order A: ASCII-earlier key has SuppressReview=true, later alias has SuppressReview=false
	cachedA := map[string]Finding{
		sdkPath: {
			Path: sdkPath, Title: "SDK (abs suppressed)", Risk: "review", SuppressReview: true,
		},
		"~/dev/local-toolchain/sdk": {
			Path: "~/dev/local-toolchain/sdk", Title: "SDK (tilde legacy)", Risk: "review", SuppressReview: false,
		},
		"/private/tmp/huge-dump.bin": {
			Path: "/private/tmp/huge-dump.bin", Title: "Tmp (canonical suppressed)", Risk: "review", SuppressReview: true,
		},
		"/tmp/huge-dump.bin": {
			Path: "/tmp/huge-dump.bin", Title: "Tmp (alias legacy)", Risk: "review", SuppressReview: false,
		},
		"~/work/<user>/cache": {
			Path: "~/work/<user>/cache", Title: "Work (redacted suppressed)", Risk: "review", SuppressReview: true,
		},
		"~/work/alice/cache": {
			Path: "~/work/alice/cache", Title: "Work (plain legacy)", Risk: "review", SuppressReview: false,
		},
		vendorPath: {
			Path: vendorPath, Title: "Vendor (abs suppressed)", Risk: "review", SuppressReview: true,
		},
		"~/Library/Application Support/VendorAlias": {
			Path: "~/Library/Application Support/VendorAlias", Title: "Vendor (tilde legacy)", Risk: "review", SuppressReview: false,
		},
	}

	// Order B (reversed): ASCII-earlier key has SuppressReview=false, later alias has SuppressReview=true
	cachedB := map[string]Finding{
		sdkPath: {
			Path: sdkPath, Title: "SDK (abs legacy)", Risk: "review", SuppressReview: false,
		},
		"~/dev/local-toolchain/sdk": {
			Path: "~/dev/local-toolchain/sdk", Title: "SDK (tilde suppressed)", Risk: "review", SuppressReview: true,
		},
		"/private/tmp/huge-dump.bin": {
			Path: "/private/tmp/huge-dump.bin", Title: "Tmp (canonical legacy)", Risk: "review", SuppressReview: false,
		},
		"/tmp/huge-dump.bin": {
			Path: "/tmp/huge-dump.bin", Title: "Tmp (alias suppressed)", Risk: "review", SuppressReview: true,
		},
		"~/work/<user>/cache": {
			Path: "~/work/<user>/cache", Title: "Work (redacted legacy)", Risk: "review", SuppressReview: false,
		},
		"~/work/alice/cache": {
			Path: "~/work/alice/cache", Title: "Work (plain suppressed)", Risk: "review", SuppressReview: true,
		},
		vendorPath: {
			Path: vendorPath, Title: "Vendor (abs legacy)", Risk: "review", SuppressReview: false,
		},
		"~/Library/Application Support/VendorAlias": {
			Path: "~/Library/Application Support/VendorAlias", Title: "Vendor (tilde suppressed)", Risk: "review", SuppressReview: true,
		},
	}

	for name, cached := range map[string]map[string]Finding{"orderA": cachedA, "orderB": cachedB} {
		merged := MergeFindings(makeBase(), snap, map[string]int64{}, config.DefaultConfig(), cached)
		if len(merged) != 0 {
			t.Fatalf("%s: expected 0 review items when any alias has SuppressReview=true, got %+v", name, merged)
		}
		d := BuildDossier(snap, map[string]int64{}, nil, cached, 10, 200<<20, false)
		if len(d.Suspects) != 0 {
			t.Fatalf("%s: expected 0 dossier suspects for suppressed aliases, got %+v", name, d.Suspects)
		}
	}
}

func TestBuildDossierTargetedSnapshotExtractsDirectChildren(t *testing.T) {
	home := "/Users/alice"
	targetRoot := "/Volumes/DataDisk/workspace"
	snap := &snapshot.Snapshot{
		ID:      "2026-12-11T10-00-00-targeted",
		Scope:   snapshot.ScopeTargeted,
		Targets: []string{targetRoot},
		System:  macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: targetRoot, Phys: 2 << 30, Files: 20, MTime: 1700000000},
				{Path: targetRoot + "/cache-dir", Phys: 500 << 20, Files: 10, MTime: 1700000000},
				{Path: targetRoot + "/cache-dir/nested", Phys: 400 << 20, Files: 5, MTime: 1700000000},
			},
			LargeFiles: []scanner.FileEntry{
				{Path: targetRoot + "/big-dump.bin", Phys: 300 << 20, MTime: 1700000000},
			},
		},
	}

	d := BuildDossier(snap, map[string]int64{}, nil, nil, 20, 10<<20, false)
	if len(d.Suspects) != 2 {
		t.Fatalf("expected 2 direct suspects under targeted root (dir + file), got %d: %+v", len(d.Suspects), d.Suspects)
	}
	got := map[string]string{}
	for _, s := range d.Suspects {
		got[s.Path] = s.EntryType
	}
	if got[targetRoot+"/cache-dir"] != "dir" || got[targetRoot+"/big-dump.bin"] != "file" {
		t.Fatalf("unexpected targeted dossier suspects: %+v", d.Suspects)
	}
	if _, hasRoot := got[targetRoot]; hasRoot {
		t.Fatalf("target root itself must not appear as a suspect")
	}
}

func TestAppendTargetedCandidatesDedupSuppressRedlineAndLimit(t *testing.T) {
	home := t.TempDir()
	targetRoot := filepath.Join(home, "custom-target")
	sshTarget := home // scanning home directly so ~/.ssh is a direct child

	snap := &snapshot.Snapshot{
		ID:      "2026-12-11T11-00-00-targeted",
		Scope:   snapshot.ScopeTargeted,
		Targets: []string{targetRoot, sshTarget},
		System:  macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: targetRoot, Phys: 5 << 30, Files: 100, MTime: 1700000000},
				{Path: filepath.Join(targetRoot, "already-builtin"), Phys: 2 << 30, Files: 10, MTime: 1700000000},
				{Path: filepath.Join(targetRoot, "suppressed-dir"), Phys: 1500 << 20, Files: 10, MTime: 1700000000},
				{Path: filepath.Join(targetRoot, "candidate-dir"), Phys: 800 << 20, Files: 12, MTime: 1700000000},
				{Path: filepath.Join(targetRoot, "candidate-dir", "deep-child"), Phys: 600 << 20, Files: 5, MTime: 1700000000},
				{Path: filepath.Join(home, ".ssh"), Phys: 50 << 20, Files: 3, MTime: 1700000000},
			},
			LargeFiles: []scanner.FileEntry{
				{Path: filepath.Join(targetRoot, "candidate-file.iso"), Phys: 900 << 20, MTime: 1700000000},
				{Path: filepath.Join(targetRoot, "already-agent.dmg"), Phys: 1 << 30, MTime: 1700000000},
			},
		},
	}

	existing := []rules.ReviewItem{
		{
			ID:          "builtin-1",
			Source:      "builtin",
			DisplayPath: "~/custom-target/already-builtin",
			Paths:       []string{"~/custom-target/already-builtin"},
			PhysBytes:   2 << 30,
		},
		{
			ID:          "agent-1",
			Source:      "agent",
			DisplayPath: "~/custom-target/already-agent.dmg",
			Paths:       []string{"~/custom-target/already-agent.dmg"},
			PhysBytes:   1 << 30,
		},
	}
	cached := map[string]Finding{
		"~/custom-target/suppressed-dir": {
			Path:           "~/custom-target/suppressed-dir",
			SuppressReview: true,
		},
	}
	deltas := map[string]int64{
		filepath.Join(targetRoot, "candidate-dir"):      100 << 20,
		filepath.Join(targetRoot, "candidate-file.iso"): 200 << 20,
	}

	got := AppendTargetedCandidates(existing, snap, deltas, config.DefaultConfig(), cached, 50)

	byPath := map[string]rules.ReviewItem{}
	for _, it := range got {
		byPath[it.DisplayPath] = it
	}
	if _, ok := byPath["~/custom-target"]; ok {
		t.Fatalf("target root itself must never be emitted as candidate")
	}
	if _, ok := byPath["~/custom-target/suppressed-dir"]; ok {
		t.Fatalf("suppressed_review path must not be emitted")
	}
	if _, ok := byPath["~/custom-target/candidate-dir/deep-child"]; ok {
		t.Fatalf("depth-2 child must not be emitted as targeted candidate")
	}
	if byPath["~/custom-target/already-builtin"].Source != "builtin" {
		t.Fatalf("builtin item should not be overwritten or duplicated")
	}
	if byPath["~/custom-target/already-agent.dmg"].Source != "agent" {
		t.Fatalf("agent item should not be overwritten or duplicated")
	}

	dirItem, ok := byPath["~/custom-target/candidate-dir"]
	if !ok || dirItem.Source != "targeted" || dirItem.Category != "定向扫描 · 目录" || dirItem.Risk != "review" || dirItem.ActionMode != "trash" || dirItem.DefaultAction != "keep" || dirItem.DeltaBytes != 100<<20 {
		t.Fatalf("unexpected targeted dir item: %+v", dirItem)
	}
	fileItem, ok := byPath["~/custom-target/candidate-file.iso"]
	if !ok || fileItem.Source != "targeted" || fileItem.Category != "定向扫描 · 大文件" || fileItem.Risk != "review" || fileItem.ActionMode != "trash" || fileItem.DeltaBytes != 200<<20 {
		t.Fatalf("unexpected targeted file item: %+v", fileItem)
	}
	sshItem, ok := byPath["~/.ssh"]
	if !ok || sshItem.Source != "targeted" || sshItem.Risk != "redline" || sshItem.ActionMode != "redline" {
		t.Fatalf("expected ~/.ssh targeted candidate to be redline-protected, got %+v", sshItem)
	}

	// No-op on full snapshots
	fullSnap := &snapshot.Snapshot{ID: "full-1", Scope: snapshot.ScopeFull, Targets: []string{targetRoot}, Scan: snap.Scan}
	unchanged := AppendTargetedCandidates(existing, fullSnap, deltas, config.DefaultConfig(), cached, 50)
	if len(unchanged) != len(existing) {
		t.Fatalf("expected AppendTargetedCandidates to be no-op for full snapshot")
	}
}
