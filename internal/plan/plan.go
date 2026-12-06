package plan

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	ActionKeep            = "keep"
	ActionBackupThenTrash = "backup_then_trash"
	ActionTrash           = "trash"
	ActionCommand         = "command"

	HistoryCompleted = "completed"
	HistoryFailed    = "failed"
)

// PlanEntry represents one reviewed item decision inside Cleanup Plan (plan.json).
type PlanEntry struct {
	ID             string   `json:"id"`
	RuleID         string   `json:"rule_id,omitempty"`
	Source         string   `json:"source,omitempty"`
	Title          string   `json:"title"`
	Category       string   `json:"category,omitempty"`
	Action         string   `json:"action"` // keep | backup_then_trash | trash | command
	ActionMode     string   `json:"action_mode,omitempty"`
	Risk           string   `json:"risk,omitempty"`
	ReDownloadCost string   `json:"re_download_cost,omitempty"`
	DisplayPath    string   `json:"path"`
	Paths          []string `json:"paths,omitempty"`
	Command        string   `json:"command,omitempty"`
	PhysBytes      uint64   `json:"phys_bytes"`
	DeltaBytes     int64    `json:"delta_bytes,omitempty"`
}

// Plan represents the persisted Cleanup Plan reviewed by the user.
type Plan struct {
	Version    int         `json:"version"`
	UpdatedAt  string      `json:"updated_at"`
	SnapshotID string      `json:"snapshot_id,omitempty"`
	BackupRoot string      `json:"backup_root,omitempty"`
	Items      []PlanEntry `json:"items"`
}

// HistoryEntry records a single executed cleanup or cold-backup action.
type HistoryEntry struct {
	ID          string   `json:"id"`
	RuleID      string   `json:"rule_id,omitempty"`
	Title       string   `json:"title"`
	Action      string   `json:"action"`
	DisplayPath string   `json:"path"`
	Paths       []string `json:"paths,omitempty"`
	PhysBytes   uint64   `json:"phys_bytes"`
	ExecutedAt  string   `json:"executed_at"`
	ArchivePath string   `json:"archive_path,omitempty"`
	SHA256      string   `json:"sha256,omitempty"`
	RestorePath string   `json:"restore_path,omitempty"`
	Command     string   `json:"command,omitempty"`
	Status      string   `json:"status"` // completed | failed
	Error       string   `json:"error,omitempty"`
}

// HistoryFile persists multi-round execution history in history.json.
type HistoryFile struct {
	UpdatedAt string         `json:"updated_at"`
	Entries   []HistoryEntry `json:"entries"`
}

func PlanPath(dataDir string) string {
	return filepath.Join(dataDir, "plan.json")
}

func HistoryPath(dataDir string) string {
	return filepath.Join(dataDir, "history.json")
}

// ConcretePaths returns actionable path targets for a PlanEntry, excluding
// CLI label strings and multi-item summary placeholders when Paths is omitted.
func ConcretePaths(it PlanEntry) []string {
	if len(it.Paths) > 0 {
		out := make([]string, 0, len(it.Paths))
		for _, p := range it.Paths {
			if t := strings.TrimSpace(p); t != "" {
				out = append(out, t)
			}
		}
		return out
	}
	dp := strings.TrimSpace(it.DisplayPath)
	if dp == "" || strings.HasPrefix(dp, "[CLI命令]") || isSummaryDisplayPath(dp) {
		return nil
	}
	return []string{dp}
}

func isSummaryDisplayPath(dp string) bool {
	idx := strings.LastIndex(dp, " (+")
	return idx > 0 && strings.HasSuffix(dp, " 项)")
}

// ValidatePlan validates structural invariants and redline safety on a Cleanup Plan.
func ValidatePlan(p *Plan) error {
	if p == nil {
		return fmt.Errorf("plan is nil")
	}
	if p.Version == 0 {
		p.Version = 1
	}
	seenIDs := make(map[string]bool, len(p.Items))
	for i, it := range p.Items {
		if strings.TrimSpace(it.ID) == "" {
			return fmt.Errorf("plan item[%d] missing id", i)
		}
		if seenIDs[it.ID] {
			return fmt.Errorf("duplicate plan item id %q", it.ID)
		}
		seenIDs[it.ID] = true
		switch it.Action {
		case ActionKeep, ActionBackupThenTrash, ActionTrash, ActionCommand:
		default:
			return fmt.Errorf("plan item %q has invalid action %q", it.ID, it.Action)
		}
		if it.Action != ActionKeep && it.Risk == "redline" {
			return fmt.Errorf("redline item %q cannot be assigned action %q", it.ID, it.Action)
		}
		if it.Action == ActionCommand && strings.TrimSpace(it.Command) == "" {
			return fmt.Errorf("command action for %q requires non-empty command", it.ID)
		}
		if it.Action == ActionTrash || it.Action == ActionBackupThenTrash {
			if len(ConcretePaths(it)) == 0 {
				return fmt.Errorf("item %q requires at least one concrete path", it.ID)
			}
		}
	}
	return nil
}

// LoadPlan loads plan.json. If it does not exist, returns an empty Plan with exists=false.
// If it exists but is corrupted, returns an error rather than swallowing it.
func LoadPlan(dataDir string) (plan *Plan, exists bool, err error) {
	p := PlanPath(dataDir)
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &Plan{Version: 1, Items: []PlanEntry{}}, false, nil
		}
		return nil, true, fmt.Errorf("read plan %s: %w", p, err)
	}
	var out Plan
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, true, fmt.Errorf("parse plan %s: %w", p, err)
	}
	if out.Version == 0 {
		out.Version = 1
	}
	if out.Items == nil {
		out.Items = []PlanEntry{}
	}
	return &out, true, nil
}

// SavePlan validates and atomically writes plan.json.
func SavePlan(dataDir string, p *Plan) error {
	if err := ValidatePlan(p); err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	if p.Items == nil {
		p.Items = []PlanEntry{}
	}
	p.UpdatedAt = time.Now().Format(time.RFC3339)
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(PlanPath(dataDir), raw)
}

// LoadHistory loads history.json. Returns an empty HistoryFile if missing;
// returns an explicit error if corrupted (never silently overwrites).
func LoadHistory(dataDir string) (*HistoryFile, error) {
	p := HistoryPath(dataDir)
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return &HistoryFile{Entries: []HistoryEntry{}}, nil
		}
		return nil, fmt.Errorf("read history %s: %w", p, err)
	}
	var hf HistoryFile
	if err := json.Unmarshal(raw, &hf); err != nil {
		return nil, fmt.Errorf("parse history %s: %w", p, err)
	}
	if hf.Entries == nil {
		hf.Entries = []HistoryEntry{}
	}
	return &hf, nil
}

// AppendHistory safely merges new HistoryEntry records into history.json.
// If existing history.json is corrupted, refuses to overwrite and returns an error.
func AppendHistory(dataDir string, entries []HistoryEntry) error {
	if len(entries) == 0 {
		return nil
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	hf, err := LoadHistory(dataDir)
	if err != nil {
		return fmt.Errorf("load existing history (refusing to overwrite): %w", err)
	}
	hf.Entries = append(hf.Entries, entries...)
	hf.UpdatedAt = time.Now().Format(time.RFC3339)
	raw, err := json.MarshalIndent(hf, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteFile(HistoryPath(dataDir), raw)
}

func atomicWriteFile(target string, data []byte) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return err
	}
	cleanup = false
	return nil
}
