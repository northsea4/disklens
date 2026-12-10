package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestIgnoreMatchAndWatchdog(t *testing.T) {
	home := "/Users/alice"
	cfg := DefaultConfig()
	if err := cfg.AddIgnore(IgnoreRule{
		Match:        "~/dev/example-db/data",
		Type:         MatchExact,
		Reason:       "local db",
		WarnAboveGB:  25,
		WarnGrowthGB: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddIgnore(IgnoreRule{
		Match: "~/dev/**/node_modules",
		Type:  MatchGlob,
	}); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AddIgnore(IgnoreRule{
		Match: "jetbrains-index",
		Type:  MatchRuleID,
	}); err != nil {
		t.Fatal(err)
	}

	// Exact match under threshold -> ignored without wake
	r, wake := cfg.MatchIgnore(home, "~/dev/example-db/data", "x", 20<<30, 1<<30)
	if r == nil || wake != "" {
		t.Fatalf("expected silent ignore, got rule=%v wake=%q", r, wake)
	}
	// Exact match over threshold -> ignored WITH wake reason
	r, wake = cfg.MatchIgnore(home, "/Users/alice/dev/example-db/data", "x", 26<<30, 4<<30)
	if r == nil || wake == "" {
		t.Fatalf("expected watchdog wake reason, got rule=%v wake=%q", r, wake)
	}
	// Glob match
	r, _ = cfg.MatchIgnore(home, "~/dev/web/app/node_modules", "dev-art", 1<<30, 0)
	if r == nil {
		t.Fatalf("expected glob match for node_modules")
	}
	// Rule ID match
	r, _ = cfg.MatchIgnore(home, "~/Library/Caches/JetBrains", "jetbrains-index", 2<<30, 0)
	if r == nil {
		t.Fatalf("expected rule_id match")
	}
}

func TestLoadCorruptConfigRefusesSilentOverwrite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte("ignore: [broken: yaml: {"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p); err == nil {
		t.Fatalf("expected parse error on corrupted config.yaml")
	}
}

func TestAddIgnoreTypeValidation(t *testing.T) {
	cfg := DefaultConfig()

	if err := cfg.AddIgnore(IgnoreRule{Match: "~/dev/**/dist"}); err != nil {
		t.Fatalf("expected empty type with glob to auto-detect, got %v", err)
	}
	if cfg.Ignore[0].Type != MatchGlob {
		t.Fatalf("expected auto-detected glob type, got %q", cfg.Ignore[0].Type)
	}
	if err := cfg.AddIgnore(IgnoreRule{Match: "~/dev/cache"}); err != nil {
		t.Fatalf("expected empty type without glob to auto-detect exact, got %v", err)
	}
	if cfg.Ignore[1].Type != MatchExact {
		t.Fatalf("expected auto-detected exact type, got %q", cfg.Ignore[1].Type)
	}
	for _, validType := range []string{MatchExact, MatchGlob, MatchRuleID} {
		if err := cfg.AddIgnore(IgnoreRule{Match: "item-" + validType, Type: validType}); err != nil {
			t.Fatalf("expected valid type %q to succeed, got %v", validType, err)
		}
	}
	if err := cfg.AddIgnore(IgnoreRule{Match: "~/dev/.*", Type: "regex"}); err == nil {
		t.Fatalf("expected invalid ignore type regex to fail")
	}
	if err := cfg.AddIgnore(IgnoreRule{Match: "   ", Type: MatchExact}); err == nil {
		t.Fatalf("expected empty ignore match to fail")
	}
	if err := cfg.AddIgnore(IgnoreRule{Match: "~/dev/bad", Type: MatchExact, WarnAboveGB: -1}); err == nil {
		t.Fatalf("expected negative warn_above_gb to fail")
	}

	// Verify ** prefix boundary does not match sibling directory dev-other
	if err := cfg.AddIgnore(IgnoreRule{Match: "~/dev/**/node_modules", Type: MatchGlob}); err != nil {
		t.Fatal(err)
	}
	if r, _ := cfg.MatchIgnore("/Users/alice", "~/dev-other/app/node_modules", "", 1<<30, 0); r != nil {
		t.Fatalf("expected ~/dev/**/node_modules not to match sibling ~/dev-other/app/node_modules, got %+v", r)
	}
}

func TestScanIncludeAddRemoveAndRoundTrip(t *testing.T) {
	cfg := DefaultConfig()
	if err := cfg.AddScanInclude("   "); err == nil {
		t.Fatalf("expected empty scan_include to fail")
	}
	if err := cfg.AddScanInclude(" /Volumes/Data "); err != nil {
		t.Fatalf("AddScanInclude failed: %v", err)
	}
	if err := cfg.AddScanInclude("/Volumes/Data"); err != nil {
		t.Fatalf("duplicate AddScanInclude failed: %v", err)
	}
	if len(cfg.ScanInclude) != 1 || cfg.ScanInclude[0] != "/Volumes/Data" {
		t.Fatalf("unexpected ScanInclude after dedup: %+v", cfg.ScanInclude)
	}

	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := Save(p, cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "extra:") {
		t.Fatalf("expected empty Extra not to emit extra key, got:\n%s", string(raw))
	}

	loaded, err := Load(p)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(loaded.ScanInclude) != 1 || loaded.ScanInclude[0] != "/Volumes/Data" {
		t.Fatalf("unexpected ScanInclude after Load: %+v", loaded.ScanInclude)
	}
	if loaded.RemoveScanInclude("/not/present") {
		t.Fatalf("expected RemoveScanInclude on missing path to return false")
	}
	if !loaded.RemoveScanInclude("/Volumes/Data") {
		t.Fatalf("expected RemoveScanInclude on existing path to return true")
	}
	if len(loaded.ScanInclude) != 0 {
		t.Fatalf("expected empty ScanInclude after removal, got %+v", loaded.ScanInclude)
	}
}

func TestSaveLoadPreservesUnknownTopLevelFields(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.yaml")
	initialYAML := `version: 1
max_snapshots: 15
future_flag: true
custom_nested:
  threshold: 42
  tags:
    - alpha
    - beta
`
	if err := os.WriteFile(p, []byte(initialYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if err := cfg.AddScanInclude("/data/workspace"); err != nil {
		t.Fatal(err)
	}
	if err := Save(p, cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("yaml.Unmarshal saved config failed: %v", err)
	}
	if flag, ok := doc["future_flag"].(bool); !ok || !flag {
		t.Fatalf("expected unknown top-level field future_flag=true preserved, got %#v", doc["future_flag"])
	}
	nested, ok := doc["custom_nested"].(map[string]any)
	if !ok || nested["threshold"] != 42 {
		t.Fatalf("expected unknown nested field preserved, got %#v", doc["custom_nested"])
	}
	if _, hasExtraKey := doc["extra"]; hasExtraKey {
		t.Fatalf("expected inline Extra not to serialize literal 'extra' key, got:\n%s", string(raw))
	}

	reloaded, err := Load(p)
	if err != nil {
		t.Fatalf("second Load failed: %v", err)
	}
	if len(reloaded.ScanInclude) != 1 || reloaded.ScanInclude[0] != "/data/workspace" {
		t.Fatalf("expected scan_include preserved across round-trip, got %+v", reloaded.ScanInclude)
	}
	if reloaded.MaxSnapshots != 15 {
		t.Fatalf("expected max_snapshots=15 preserved, got %d", reloaded.MaxSnapshots)
	}
}
