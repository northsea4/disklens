package config

import (
	"os"
	"path/filepath"
	"testing"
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
