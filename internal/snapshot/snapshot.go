package snapshot

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/northsea4/disklens/internal/macos"
	"github.com/northsea4/disklens/internal/scanner"
)

const (
	ScopeFull     = "full"
	ScopeTargeted = "targeted"
)

// ErrNoSnapshots is returned when no saved snapshots exist in dataDir yet.
var ErrNoSnapshots = errors.New("未找到历史快照")

// ErrSnapshotNotFound is returned when a requested snapshot ID does not exist.
var ErrSnapshotNotFound = errors.New("未找到指定快照")

// ErrInvalidSnapshotID is returned when a snapshot ID contains illegal characters or path traversal.
var ErrInvalidSnapshotID = errors.New("非法的快照 ID")

type Snapshot struct {
	ID        string              `json:"id"`
	CreatedAt string              `json:"created_at"`
	Scope     string              `json:"scope,omitempty"`
	Targets   []string            `json:"targets,omitempty"`
	System    macos.SystemContext `json:"system"`
	Scan      scanner.ScanResult  `json:"scan"`
}

// EffectiveScope normalizes the snapshot scope, treating legacy/empty values as ScopeFull.
func (s *Snapshot) EffectiveScope() string {
	if s != nil && s.Scope == ScopeTargeted {
		return ScopeTargeted
	}
	return ScopeFull
}

type Meta struct {
	ID            string   `json:"id"`
	FilePath      string   `json:"file_path"`
	CreatedAt     string   `json:"created_at"`
	Scope         string   `json:"scope"`
	Targets       []string `json:"targets,omitempty"`
	RootUsedBytes uint64   `json:"root_used_bytes"`
	RootFreeBytes uint64   `json:"root_free_bytes"`
	RootUsedPct   float64  `json:"root_used_pct"`
	ScannedPhys   uint64   `json:"scanned_phys"`
	TotalFiles    uint64   `json:"total_files"`
}

func (s *Snapshot) toMeta(filePath string) Meta {
	var targets []string
	if len(s.Targets) > 0 {
		targets = append([]string(nil), s.Targets...)
	}
	return Meta{
		ID:            s.ID,
		FilePath:      filePath,
		CreatedAt:     s.CreatedAt,
		Scope:         s.EffectiveScope(),
		Targets:       targets,
		RootUsedBytes: s.System.RootDisk.UsedBytes,
		RootFreeBytes: s.System.RootDisk.FreeBytes,
		RootUsedPct:   s.System.RootDisk.UsedPct,
		ScannedPhys:   s.Scan.TotalPhys,
		TotalFiles:    s.Scan.TotalFiles,
	}
}

func Dir(dataDir string) string {
	return filepath.Join(dataDir, "snapshots")
}

func validateSnapshotID(id string) error {
	if id == "" || strings.TrimSpace(id) != id {
		return fmt.Errorf("%w: %q", ErrInvalidSnapshotID, id)
	}
	if strings.HasPrefix(id, ".") || strings.Contains(id, "..") || strings.ContainsAny(id, `/\`) || filepath.Base(id) != id {
		return fmt.Errorf("%w: %q", ErrInvalidSnapshotID, id)
	}
	for _, r := range id {
		isAlphaNum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !isAlphaNum && r != '-' && r != '_' && r != '.' {
			return fmt.Errorf("%w: %q", ErrInvalidSnapshotID, id)
		}
	}
	return nil
}

func nextUniqueID(sdir, baseID string) string {
	candidate := baseID
	for suffix := 2; ; suffix++ {
		if _, err := os.Stat(filepath.Join(sdir, candidate+".json.gz")); os.IsNotExist(err) {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", baseID, suffix)
	}
}

// Save writes a compressed .json.gz snapshot and prunes older snapshots of the same scope beyond maxKeep.
func Save(dataDir string, snap *Snapshot, maxKeep int) (string, error) {
	if snap == nil {
		return "", errors.New("快照不能为空")
	}
	sdir := Dir(dataDir)
	if err := os.MkdirAll(sdir, 0o755); err != nil {
		return "", err
	}
	scope := snap.EffectiveScope()
	snap.Scope = scope

	now := time.Now()
	if snap.ID == "" {
		baseID := now.Format("2006-01-02T15-04-05")
		if scope == ScopeTargeted {
			baseID += "-targeted"
		}
		snap.ID = nextUniqueID(sdir, baseID)
	} else if err := validateSnapshotID(snap.ID); err != nil {
		return "", err
	}
	if snap.CreatedAt == "" {
		snap.CreatedAt = now.Format(time.RFC3339)
	}

	outPath := filepath.Join(sdir, snap.ID+".json.gz")
	f, err := os.CreateTemp(sdir, "."+snap.ID+".json.gz.tmp-*")
	if err != nil {
		return "", err
	}
	tmpPath := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	gz := gzip.NewWriter(f)
	enc := json.NewEncoder(gz)
	if err := enc.Encode(snap); err != nil {
		_ = gz.Close()
		_ = f.Close()
		return "", err
	}
	if err := gz.Close(); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return "", err
	}
	cleanup = false

	if maxKeep > 0 {
		_ = pruneOld(sdir, scope, maxKeep)
	}
	return outPath, nil
}

type loadedSnapshot struct {
	filePath string
	snap     *Snapshot
}

func compareSnapshotDesc(a, b *Snapshot) bool {
	if a == nil || b == nil {
		return a != nil
	}
	ta, errA := time.Parse(time.RFC3339Nano, a.CreatedAt)
	tb, errB := time.Parse(time.RFC3339Nano, b.CreatedAt)
	if errA == nil && errB == nil {
		if !ta.Equal(tb) {
			return ta.After(tb)
		}
	} else if a.CreatedAt != b.CreatedAt {
		return a.CreatedAt > b.CreatedAt
	}
	return a.ID > b.ID
}

func loadAllSorted(sdir string) ([]loadedSnapshot, error) {
	files, err := listFiles(sdir)
	if err != nil {
		return nil, err
	}
	loaded := make([]loadedSnapshot, 0, len(files))
	var firstErr error
	for _, fn := range files {
		s, err := Load(fn)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		loaded = append(loaded, loadedSnapshot{filePath: fn, snap: s})
	}
	if len(loaded) == 0 && firstErr != nil {
		return nil, firstErr
	}
	sort.SliceStable(loaded, func(i, j int) bool {
		return compareSnapshotDesc(loaded[i].snap, loaded[j].snap)
	})
	return loaded, nil
}

func pruneOld(sdir, scope string, maxKeep int) error {
	loaded, err := loadAllSorted(sdir)
	if err != nil {
		return err
	}
	var matched []loadedSnapshot
	for _, item := range loaded {
		if item.snap.EffectiveScope() == scope {
			matched = append(matched, item)
		}
	}
	if len(matched) <= maxKeep {
		return nil
	}
	for _, old := range matched[maxKeep:] {
		_ = os.Remove(old.filePath)
	}
	return nil
}

func listFiles(sdir string) ([]string, error) {
	entries, err := os.ReadDir(sdir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json.gz") {
			out = append(out, filepath.Join(sdir, e.Name()))
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out, nil
}

// Load reads a single .json.gz snapshot file.
func Load(path string) (*Snapshot, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	var s Snapshot
	if err := json.NewDecoder(gz).Decode(&s); err != nil {
		return nil, err
	}
	return &s, nil
}

// LoadByID loads a snapshot by its validated ID, returning ErrInvalidSnapshotID or ErrSnapshotNotFound on mismatch.
func LoadByID(dataDir, id string) (*Snapshot, error) {
	if err := validateSnapshotID(id); err != nil {
		return nil, err
	}
	path := filepath.Join(Dir(dataDir), id+".json.gz")
	snap, err := Load(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %s", ErrSnapshotNotFound, id)
		}
		return nil, err
	}
	return snap, nil
}

// LoadLatest returns the newest snapshot across all scopes (sorted by CreatedAt desc, then ID desc).
func LoadLatest(dataDir string) (*Snapshot, error) {
	loaded, err := loadAllSorted(Dir(dataDir))
	if err != nil {
		return nil, err
	}
	if len(loaded) == 0 {
		return nil, fmt.Errorf("%w（目录 %s 为空，请先运行 `disklens scan`）", ErrNoSnapshots, Dir(dataDir))
	}
	return loaded[0].snap, nil
}

// LoadLatestFull returns the latest two full-disk snapshots and all full-disk snapshot paths.
func LoadLatestFull(dataDir string) (*Snapshot, *Snapshot, []string, error) {
	loaded, err := loadAllSorted(Dir(dataDir))
	if err != nil {
		return nil, nil, nil, err
	}
	var fulls []loadedSnapshot
	for _, item := range loaded {
		if item.snap.EffectiveScope() == ScopeFull {
			fulls = append(fulls, item)
		}
	}
	if len(fulls) == 0 {
		return nil, nil, nil, fmt.Errorf("%w（目录 %s 为空，请先运行 `disklens scan`）", ErrNoSnapshots, Dir(dataDir))
	}
	files := make([]string, len(fulls))
	for i, item := range fulls {
		files[i] = item.filePath
	}
	var prev *Snapshot
	if len(fulls) >= 2 {
		prev = fulls[1].snap
	}
	return fulls[0].snap, prev, files, nil
}

// LoadLatestTwo returns (latest, previous, allFullFiles, error) for full-disk snapshots.
// previous may be nil if only one full snapshot exists.
func LoadLatestTwo(dataDir string) (*Snapshot, *Snapshot, []string, error) {
	return LoadLatestFull(dataDir)
}

func normalizedTargetSet(targets []string) []string {
	if len(targets) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(targets))
	out := make([]string, 0, len(targets))
	for _, t := range targets {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		cleaned := filepath.Clean(t)
		if !seen[cleaned] {
			seen[cleaned] = true
			out = append(out, cleaned)
		}
	}
	sort.Strings(out)
	return out
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// LoadPreviousFor returns the immediately preceding comparable snapshot for current:
// - for ScopeFull: the previous full snapshot
// - for ScopeTargeted: the previous targeted snapshot with the exact same normalized target set
func LoadPreviousFor(dataDir string, current *Snapshot) (*Snapshot, error) {
	if current == nil {
		return nil, nil
	}
	loaded, err := loadAllSorted(Dir(dataDir))
	if err != nil {
		return nil, err
	}
	startIdx := 0
	foundCurrent := false
	for i, item := range loaded {
		if item.snap.ID == current.ID {
			startIdx = i + 1
			foundCurrent = true
			break
		}
	}

	curScope := current.EffectiveScope()
	var curTargets []string
	if curScope == ScopeTargeted {
		curTargets = normalizedTargetSet(current.Targets)
	}

	for i := startIdx; i < len(loaded); i++ {
		cand := loaded[i].snap
		if cand.ID == current.ID {
			continue
		}
		if !foundCurrent && !compareSnapshotDesc(current, cand) {
			continue
		}
		if cand.EffectiveScope() != curScope {
			continue
		}
		if curScope == ScopeTargeted {
			if !equalStringSlices(curTargets, normalizedTargetSet(cand.Targets)) {
				continue
			}
		}
		return cand, nil
	}
	return nil, nil
}

// ComputeDirDeltas calculates (curr.Phys - prev.Phys) for each directory and large-file path.
func ComputeDirDeltas(prev, curr *Snapshot) map[string]int64 {
	deltas := make(map[string]int64)
	if prev == nil || curr == nil {
		return deltas
	}
	prevMap := make(map[string]uint64, len(prev.Scan.Dirs))
	for _, d := range prev.Scan.Dirs {
		prevMap[d.Path] = d.Phys
	}
	for _, d := range curr.Scan.Dirs {
		if old, ok := prevMap[d.Path]; ok {
			deltas[d.Path] = int64(d.Phys) - int64(old)
		} else {
			deltas[d.Path] = int64(d.Phys)
		}
	}
	prevFiles := make(map[string]uint64, len(prev.Scan.LargeFiles))
	for _, f := range prev.Scan.LargeFiles {
		prevFiles[f.Path] = f.Phys
	}
	for _, f := range curr.Scan.LargeFiles {
		if _, exists := deltas[f.Path]; exists {
			continue
		}
		if old, ok := prevFiles[f.Path]; ok {
			deltas[f.Path] = int64(f.Phys) - int64(old)
		} else {
			deltas[f.Path] = int64(f.Phys)
		}
	}
	return deltas
}

// ListMetas returns lightweight metadata for all stored snapshots (full + targeted, newest first).
func ListMetas(dataDir string) ([]Meta, error) {
	loaded, err := loadAllSorted(Dir(dataDir))
	if err != nil {
		// If directory has unreadable files only, return empty slice? Wait: preserve error on IO issues,
		// and return empty if dir doesn't exist (loadAllSorted returns nil, nil for non-existent dir).
		return nil, err
	}
	metas := make([]Meta, 0, len(loaded))
	for _, item := range loaded {
		metas = append(metas, item.snap.toMeta(item.filePath))
	}
	return metas, nil
}
