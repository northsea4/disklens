package rules

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/northsea4/disklens/internal/config"
	"github.com/northsea4/disklens/internal/macos"
	"github.com/northsea4/disklens/internal/scanner"
	"github.com/northsea4/disklens/internal/snapshot"
)

func TestBuiltinRulesPreserveModules2(t *testing.T) {
	all, err := LoadAll("")
	if err != nil {
		t.Fatalf("LoadAll failed: %v", err)
	}
	if len(all) < 20 {
		t.Fatalf("expected >= 20 builtin rules, got %d", len(all))
	}

	home := "/Users/tester"
	snap := &snapshot.Snapshot{
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: home + "/.gradle/caches", Phys: 5 << 30},
				{Path: home + "/.gradle/caches/8.14", Phys: 3 << 30, Files: 100},
				{Path: home + "/.gradle/caches/modules-2", Phys: 2 << 30, Files: 50},
			},
		},
	}

	items, _ := Evaluate(snap, map[string]int64{}, config.DefaultConfig(), all)
	var foundTransforms, foundModules bool
	for _, it := range items {
		if it.RuleID == "gradle-transforms" {
			foundTransforms = true
			if len(it.Paths) != 1 || it.Paths[0] != "~/.gradle/caches/8.14" {
				t.Fatalf("gradle-transforms must preserve modules-2, got paths=%v", it.Paths)
			}
		}
		if it.RuleID == "gradle-modules-2" {
			foundModules = true
			if it.DefaultAction != "keep" {
				t.Fatalf("gradle-modules-2 default action must be keep, got %s", it.DefaultAction)
			}
		}
	}
	if !foundTransforms || !foundModules {
		t.Fatalf("expected both gradle-transforms and gradle-modules-2, got %v %v", foundTransforms, foundModules)
	}
}

func TestMobileSyncIsRedlineAndNeverOrphan(t *testing.T) {
	all, err := LoadAll("")
	if err != nil {
		t.Fatalf("LoadAll failed: %v", err)
	}
	home := "/Users/tester"
	msPath := home + "/Library/Application Support/MobileSync"
	snap := &snapshot.Snapshot{
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: msPath, Phys: 3 << 30, Files: 1200, MTime: 1700000000},
			},
		},
	}

	items, _ := Evaluate(snap, map[string]int64{}, config.DefaultConfig(), all)
	var gotRedline bool
	for _, it := range items {
		if it.Source == "orphan" && it.DisplayPath == "~/Library/Application Support/MobileSync" {
			t.Fatalf("MobileSync must never be flagged as orphan: %+v", it)
		}
		if it.RuleID == "redline-mobilesync" {
			gotRedline = true
			if it.Risk != "redline" || it.ActionMode != "redline" || it.DefaultAction != "keep" {
				t.Fatalf("unexpected MobileSync redline item: %+v", it)
			}
		}
	}
	if !gotRedline {
		t.Fatalf("expected redline-mobilesync rule match for MobileSync")
	}

	// Even with no rules loaded, detectOrphanApps must ignore MobileSync case-insensitively.
	orphanOnly, _ := Evaluate(snap, map[string]int64{}, config.DefaultConfig(), nil)
	for _, it := range orphanOnly {
		if it.DisplayPath == "~/Library/Application Support/MobileSync" {
			t.Fatalf("detectOrphanApps must skip MobileSync even without builtin rules, got %+v", it)
		}
	}
}

func TestProjectArtifactIDStableAcrossRankChanges(t *testing.T) {
	home := "/Users/tester"
	pA := home + "/dev/group1/app/node_modules"
	pB := home + "/dev/group2/app/node_modules"

	snap1 := &snapshot.Snapshot{
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: pA, Phys: 500 << 20, Files: 100, MTime: 1700000000},
				{Path: pB, Phys: 200 << 20, Files: 80, MTime: 1700000000},
			},
		},
	}
	snap2 := &snapshot.Snapshot{
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: pA, Phys: 200 << 20, Files: 100, MTime: 1700000000},
				{Path: pB, Phys: 900 << 20, Files: 80, MTime: 1700000000},
			},
		},
	}

	items1, _ := Evaluate(snap1, map[string]int64{}, config.DefaultConfig(), nil)
	items2, _ := Evaluate(snap2, map[string]int64{}, config.DefaultConfig(), nil)

	idByPath := func(items []ReviewItem) map[string]string {
		m := make(map[string]string, len(items))
		for _, it := range items {
			m[it.DisplayPath] = it.ID
		}
		return m
	}
	m1 := idByPath(items1)
	m2 := idByPath(items2)

	idA1, idB1 := m1["~/dev/group1/app/node_modules"], m1["~/dev/group2/app/node_modules"]
	idA2, idB2 := m2["~/dev/group1/app/node_modules"], m2["~/dev/group2/app/node_modules"]
	if idA1 == "" || idB1 == "" {
		t.Fatalf("missing artifact IDs: %+v", m1)
	}
	if idA1 != idA2 || idB1 != idB2 {
		t.Fatalf("artifact IDs drifted across rank changes: round1=(%s,%s) round2=(%s,%s)", idA1, idB1, idA2, idB2)
	}
	if idA1 == idB1 {
		t.Fatalf("distinct paths with same proj/bn must have distinct IDs, both got %s", idA1)
	}
	if !strings.HasPrefix(idA1, "artifact-") || strings.HasPrefix(idA1, "artifact-1-") || strings.HasPrefix(idA1, "artifact-2-") {
		t.Fatalf("unexpected artifact ID format: %s", idA1)
	}
}

func TestResolveRulePathsUsesSnapshotWithoutHostFS(t *testing.T) {
	home := "/nonexistent-offline-home-xyz"
	snap := &snapshot.Snapshot{
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: home + "/Library/Caches/JetBrains/GoLand2025.1", Phys: 2 << 30, Files: 200},
				{Path: home + "/Library/Caches/JetBrains/GoLand2025.1/caches", Phys: 1500 << 20, Files: 150},
				{Path: home + "/Library/Caches/JetBrains/GoLand2025.1/plugins", Phys: 500 << 20, Files: 50},
				{Path: home + "/Library/Application Support/Google/Chrome/Profile 1/Service Worker/CacheStorage", Phys: 300 << 20, Files: 40},
			},
			LargeFiles: []scanner.FileEntry{
				{Path: home + "/Downloads/ubuntu-24.04.iso", Phys: 4 << 30, MTime: 1700000000},
			},
		},
	}

	all, err := LoadAll("")
	if err != nil {
		t.Fatal(err)
	}
	all = append(all, Rule{
		ID:             "custom-iso",
		Title:          "Large ISO",
		Category:       "镜像",
		Risk:           "review",
		ReDownloadCost: "low",
		ActionMode:     "trash",
		DefaultAction:  "keep",
		Paths:          []string{"~/Downloads/*.iso"},
		Explain:        "ISO image",
	})

	items, _ := Evaluate(snap, map[string]int64{}, config.DefaultConfig(), all)
	byRule := make(map[string]ReviewItem, len(items))
	for _, it := range items {
		byRule[it.RuleID] = it
	}

	jb, ok := byRule["jetbrains-indexes"]
	if !ok {
		t.Fatalf("expected jetbrains-indexes to match purely from snapshot")
	}
	if len(jb.Paths) != 1 || jb.Paths[0] != "~/Library/Caches/JetBrains/GoLand2025.1/caches" {
		t.Fatalf("expected jetbrains-indexes to preserve plugins, got %v", jb.Paths)
	}
	if _, ok := byRule["jetbrains-plugin-zips"]; !ok {
		t.Fatalf("expected jetbrains-plugin-zips glob rule to match from snapshot")
	}
	if _, ok := byRule["chrome-sw-cache"]; !ok {
		t.Fatalf("expected chrome-sw-cache glob rule to match from snapshot")
	}
	iso, ok := byRule["custom-iso"]
	if !ok || iso.PhysBytes != 4<<30 {
		t.Fatalf("expected custom-iso file glob rule to match from snapshot fileMap, got %+v (ok=%v)", iso, ok)
	}

	// ProjectRoots with trailing slash must still detect project artifacts
	cfgSlash := config.DefaultConfig()
	cfgSlash.ProjectRoots = []string{"~/dev/"}
	artSnap := &snapshot.Snapshot{
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: home + "/dev/demo/node_modules", Phys: 300 << 20, Files: 100, MTime: 1700000000},
			},
		},
	}
	artItems, _ := Evaluate(artSnap, map[string]int64{}, cfgSlash, nil)
	if len(artItems) != 1 || artItems[0].DisplayPath != "~/dev/demo/node_modules" {
		t.Fatalf("expected trailing slash in ProjectRoots to detect node_modules, got %+v", artItems)
	}

	// ApplyIgnore must inspect secondary paths in multi-path items
	cfgMulti := config.DefaultConfig()
	if err := cfgMulti.AddIgnore(config.IgnoreRule{Match: "~/Library/Caches/Codex", Type: config.MatchExact}); err != nil {
		t.Fatal(err)
	}
	multiItem := ReviewItem{
		ID:          "codex-caches",
		DisplayPath: "~/.cache/codex-runtimes (+2 项)",
		Paths:       []string{"~/.cache/codex-runtimes", "~/Library/Caches/Codex", "~/.codex/.tmp"},
		PhysBytes:   1 << 30,
	}
	ApplyIgnore(cfgMulti, home, &multiItem)
	if !multiItem.Ignored || multiItem.IgnoreRule != "~/Library/Caches/Codex" {
		t.Fatalf("expected ApplyIgnore to match secondary path ~/Library/Caches/Codex, got %+v", multiItem)
	}

	// Long orphan folder names sharing >28-char prefix must produce distinct IDs
	longA := home + "/Library/Application Support/com.example.verylongcompanyname.product.alpha"
	longB := home + "/Library/Application Support/com.example.verylongcompanyname.product.beta"
	orphanSnap := &snapshot.Snapshot{
		System: macos.SystemContext{HomeDir: home},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: longA, Phys: 300 << 20, Files: 10},
				{Path: longB, Phys: 250 << 20, Files: 10},
			},
		},
	}
	oItems, _ := Evaluate(orphanSnap, map[string]int64{}, config.DefaultConfig(), nil)
	if len(oItems) != 2 || oItems[0].ID == oItems[1].ID {
		t.Fatalf("expected distinct orphan IDs for long names, got %+v", oItems)
	}
}

func TestDetectOrphanAppsVendorSubdirBundleIDAndConservativeCost(t *testing.T) {
	home := t.TempDir()
	// Create a real vendor subdir on disk that is not listed in snap.Scan.Dirs
	diskVendor := filepath.Join(home, "Library/Application Support/DiskVendor")
	if err := os.MkdirAll(filepath.Join(diskVendor, "Ego Lite"), 0o755); err != nil {
		t.Fatal(err)
	}

	citroVendor := filepath.Join(home, "Library/Application Support/Citro Labs")
	citroChild := filepath.Join(citroVendor, "ego lite")
	acmeVendor := filepath.Join(home, "Library/Application Support/AcmeSoft")
	shortDir := filepath.Join(home, "Library/Application Support/go")
	genericLabs := filepath.Join(home, "Library/Application Support/Labs")
	ghostDir := filepath.Join(home, "Library/Application Support/OldGhostApp")
	appleContainer := filepath.Join(home, "Library/Containers/com.apple.Safari")

	snap := &snapshot.Snapshot{
		System: macos.SystemContext{
			HomeDir: home,
			InstalledApps: []macos.InstalledApp{
				{Name: "EgoLite", DisplayName: "ego lite", BundleID: "com.example.browser"},
				{Name: "StudioApp", BundleID: "com.acmesoft.labs"},
				{Name: "Google Chrome", BundleID: "com.google.Chrome"},
			},
		},
		Scan: scanner.ScanResult{
			Dirs: []scanner.DirEntry{
				{Path: citroVendor, Phys: 600 << 20, Files: 80, MTime: 1700000000},
				{Path: citroChild, Phys: 550 << 20, Files: 75, MTime: 1700000000},
				{Path: diskVendor, Phys: 400 << 20, Files: 50, MTime: 1700000000},
				{Path: acmeVendor, Phys: 350 << 20, Files: 40, MTime: 1700000000},
				{Path: shortDir, Phys: 300 << 20, Files: 30, MTime: 1700000000},
				{Path: genericLabs, Phys: 280 << 20, Files: 25, MTime: 1700000000},
				{Path: ghostDir, Phys: 500 << 20, Files: 60, MTime: 1700000000},
				{Path: appleContainer, Phys: 900 << 20, Files: 100, MTime: 1700000000},
			},
		},
	}

	items, _ := Evaluate(snap, map[string]int64{}, config.DefaultConfig(), nil)
	byPath := make(map[string]ReviewItem, len(items))
	for _, it := range items {
		byPath[it.DisplayPath] = it
	}

	for _, mustNotFlag := range []string{
		"~/Library/Application Support/Citro Labs",
		"~/Library/Application Support/DiskVendor",
		"~/Library/Application Support/AcmeSoft",
		"~/Library/Containers/com.apple.Safari",
	} {
		if it, found := byPath[mustNotFlag]; found {
			t.Fatalf("expected %s NOT to be flagged as orphan, got %+v", mustNotFlag, it)
		}
	}

	// Short folder "go" (<4 chars) and generic segment "Labs" must not falsely match
	if _, found := byPath["~/Library/Application Support/go"]; !found {
		t.Fatalf("expected short folder ~/Library/Application Support/go not to falsely match Google Chrome")
	}
	if _, found := byPath["~/Library/Application Support/Labs"]; !found {
		t.Fatalf("expected generic segment ~/Library/Application Support/Labs not to falsely match com.acmesoft.labs")
	}

	ghost, ok := byPath["~/Library/Application Support/OldGhostApp"]
	if !ok {
		t.Fatalf("expected OldGhostApp to be flagged as orphan, got %+v", items)
	}
	if ghost.ReDownloadCost != "high" || ghost.ReDownloadCost == "zero" {
		t.Fatalf("expected orphan ReDownloadCost to be conservative 'high', got %q", ghost.ReDownloadCost)
	}
	if !strings.Contains(ghost.Explain, "厂商目录") || !strings.Contains(ghost.Explain, "核实") {
		t.Fatalf("expected orphan Explain to warn about vendor/user data, got %q", ghost.Explain)
	}
}

func TestDockerPruneExplainClarifiesScope(t *testing.T) {
	all, err := LoadAll("")
	if err != nil {
		t.Fatalf("LoadAll failed: %v", err)
	}
	var found *Rule
	for i := range all {
		if all[i].ID == "docker-prune" {
			found = &all[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("docker-prune builtin rule not found")
	}
	for _, kw := range []string{"绝不删除", "镜像", "数据卷", "BuildKit", "已停止容器", "虚拟磁盘总占用", "并非本次命令的净回收量"} {
		if !strings.Contains(found.Explain, kw) {
			t.Fatalf("expected docker-prune explain to contain %q, got %q", kw, found.Explain)
		}
	}
}
