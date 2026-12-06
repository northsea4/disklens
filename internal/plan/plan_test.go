package plan

import (
	"os"
	"testing"
)

func TestPlanValidateSaveAndLoad(t *testing.T) {
	dir := t.TempDir()

	// Invalid action rejected
	err := SavePlan(dir, &Plan{
		Items: []PlanEntry{{ID: "a", Action: "rm_rf", DisplayPath: "~/tmp"}},
	})
	if err == nil {
		t.Fatalf("expected invalid action to be rejected")
	}

	// Redline non-keep rejected
	err = SavePlan(dir, &Plan{
		Items: []PlanEntry{{ID: "redline-wechat", Risk: "redline", Action: ActionTrash, DisplayPath: "~/Library/Containers/com.tencent.xinWeChat"}},
	})
	if err == nil {
		t.Fatalf("expected redline non-keep action to be rejected")
	}

	// Multi-item summary display path without concrete Paths rejected
	err = SavePlan(dir, &Plan{
		Items: []PlanEntry{{ID: "summary-only", Action: ActionTrash, DisplayPath: "~/Library/Caches/Foo (+2 项)"}},
	})
	if err == nil {
		t.Fatalf("expected summary-only DisplayPath without Paths to be rejected")
	}

	// Duplicate IDs rejected
	err = SavePlan(dir, &Plan{
		Items: []PlanEntry{
			{ID: "dup", Action: ActionTrash, DisplayPath: "~/Library/Caches/A", Paths: []string{"~/Library/Caches/A"}},
			{ID: "dup", Action: ActionTrash, DisplayPath: "~/Library/Caches/B", Paths: []string{"~/Library/Caches/B"}},
		},
	})
	if err == nil {
		t.Fatalf("expected duplicate plan item IDs to be rejected")
	}

	// Literal directory name containing " (+" (without " 项)") stays valid
	if len(ConcretePaths(PlanEntry{DisplayPath: "~/Downloads/notes (+1)"})) != 1 {
		t.Fatalf("expected literal folder name with (+1) to stay actionable")
	}
	if len(ConcretePaths(PlanEntry{DisplayPath: "[CLI命令] pnpm store prune"})) != 0 {
		t.Fatalf("expected [CLI命令] placeholder to have no concrete paths")
	}
	if len(ConcretePaths(PlanEntry{Paths: []string{"  ", ""}})) != 0 {
		t.Fatalf("expected whitespace-only Paths slice to yield empty concrete paths")
	}

	// Valid plan saves and reloads
	err = SavePlan(dir, &Plan{
		SnapshotID: "2026-12-06T12-00-00",
		BackupRoot: "/Volumes/T7",
		Items: []PlanEntry{
			{ID: "npm-cache", Action: ActionTrash, DisplayPath: "~/.npm", Paths: []string{"~/.npm"}, PhysBytes: 1 << 30},
		},
	})
	if err != nil {
		t.Fatalf("SavePlan failed: %v", err)
	}
	loaded, exists, err := LoadPlan(dir)
	if err != nil || !exists {
		t.Fatalf("LoadPlan failed: exists=%v err=%v", exists, err)
	}
	if len(loaded.Items) != 1 || loaded.BackupRoot != "/Volumes/T7" {
		t.Fatalf("unexpected loaded plan: %+v", loaded)
	}
}

func TestAppendHistoryRefusesCorruptedFile(t *testing.T) {
	dir := t.TempDir()
	corrupt := []byte("{broken json")
	if err := os.WriteFile(HistoryPath(dir), corrupt, 0o644); err != nil {
		t.Fatal(err)
	}
	err := AppendHistory(dir, []HistoryEntry{{ID: "x", Action: ActionTrash, Status: HistoryCompleted}})
	if err == nil {
		t.Fatalf("expected AppendHistory to fail on corrupted history.json")
	}
	got, _ := os.ReadFile(HistoryPath(dir))
	if string(got) != string(corrupt) {
		t.Fatalf("expected corrupted history.json untouched, got %q", string(got))
	}
}
