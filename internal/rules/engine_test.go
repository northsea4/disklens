package rules

import (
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
