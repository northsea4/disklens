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

// ErrNoSnapshots is returned when no saved snapshots exist in dataDir yet.
var ErrNoSnapshots = errors.New("未找到历史快照")

type Snapshot struct {
	ID        string              `json:"id"`
	CreatedAt string              `json:"created_at"`
	System    macos.SystemContext `json:"system"`
	Scan      scanner.ScanResult  `json:"scan"`
}

type Meta struct {
	ID            string  `json:"id"`
	FilePath      string  `json:"file_path"`
	CreatedAt     string  `json:"created_at"`
	RootUsedBytes uint64  `json:"root_used_bytes"`
	RootFreeBytes uint64  `json:"root_free_bytes"`
	RootUsedPct   float64 `json:"root_used_pct"`
	ScannedPhys   uint64  `json:"scanned_phys"`
	TotalFiles    uint64  `json:"total_files"`
}

func Dir(dataDir string) string {
	return filepath.Join(dataDir, "snapshots")
}

// Save writes a compressed .json.gz snapshot and prunes older snapshots beyond maxKeep.
func Save(dataDir string, snap *Snapshot, maxKeep int) (string, error) {
	sdir := Dir(dataDir)
	if err := os.MkdirAll(sdir, 0o755); err != nil {
		return "", err
	}
	if snap.ID == "" {
		snap.ID = time.Now().Format("2006-01-02T15-04-05")
	}
	if snap.CreatedAt == "" {
		snap.CreatedAt = time.Now().Format(time.RFC3339)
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
		_ = pruneOld(sdir, maxKeep)
	}
	return outPath, nil
}

func pruneOld(sdir string, maxKeep int) error {
	files, err := listFiles(sdir)
	if err != nil || len(files) <= maxKeep {
		return err
	}
	// files are sorted newest-first
	for _, old := range files[maxKeep:] {
		_ = os.Remove(old)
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

// LoadLatestTwo returns (latest, previous, allFiles, error).
// previous may be nil if only one snapshot exists.
func LoadLatestTwo(dataDir string) (*Snapshot, *Snapshot, []string, error) {
	files, err := listFiles(Dir(dataDir))
	if err != nil {
		return nil, nil, nil, err
	}
	if len(files) == 0 {
		return nil, nil, nil, fmt.Errorf("%w（目录 %s 为空，请先运行 `disklens scan`）", ErrNoSnapshots, Dir(dataDir))
	}
	latest, err := Load(files[0])
	if err != nil {
		return nil, nil, files, err
	}
	var prev *Snapshot
	if len(files) >= 2 {
		prev, _ = Load(files[1])
	}
	return latest, prev, files, nil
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

// ListMetas returns lightweight metadata for all stored snapshots (newest first).
func ListMetas(dataDir string) ([]Meta, error) {
	files, err := listFiles(Dir(dataDir))
	if err != nil {
		return nil, err
	}
	metas := make([]Meta, 0, len(files))
	for _, fn := range files {
		s, err := Load(fn)
		if err != nil {
			continue
		}
		metas = append(metas, Meta{
			ID:            s.ID,
			FilePath:      fn,
			CreatedAt:     s.CreatedAt,
			RootUsedBytes: s.System.RootDisk.UsedBytes,
			RootFreeBytes: s.System.RootDisk.FreeBytes,
			RootUsedPct:   s.System.RootDisk.UsedPct,
			ScannedPhys:   s.Scan.TotalPhys,
			TotalFiles:    s.Scan.TotalFiles,
		})
	}
	return metas, nil
}
