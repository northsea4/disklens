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
