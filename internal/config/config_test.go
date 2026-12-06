package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIgnoreMatchAndWatchdog(t *testing.T) {
	home := "/Users/alice"
	cfg := DefaultConfig()
	cfg.AddIgnore(IgnoreRule{
		Match:        "~/dev/MAMP/db",
		Type:         MatchExact,
		Reason:       "local db",
		WarnAboveGB:  25,
		WarnGrowthGB: 3,
	})
	cfg.AddIgnore(IgnoreRule{
		Match: "~/dev/**/node_modules",
		Type:  MatchGlob,
	})
	cfg.AddIgnore(IgnoreRule{
		Match: "jetbrains-index",
		Type:  MatchRuleID,
	})

	// Exact match under threshold -> ignored without wake
	r, wake := cfg.MatchIgnore(home, "~/dev/MAMP/db", "x", 20<<30, 1<<30)
	if r == nil || wake != "" {
		t.Fatalf("expected silent ignore, got rule=%v wake=%q", r, wake)
	}
	// Exact match over threshold -> ignored WITH wake reason
	r, wake = cfg.MatchIgnore(home, "/Users/alice/dev/MAMP/db", "x", 26<<30, 4<<30)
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
