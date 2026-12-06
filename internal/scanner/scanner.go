package scanner

/*
#cgo CFLAGS: -O2 -Wall -Wextra
#cgo LDFLAGS: -lpthread
#include <stdlib.h>
#include "fast_scan.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"
	"unsafe"
)

type DirEntry struct {
	Path     string `json:"path"`
	Depth    int    `json:"depth"`
	Phys     uint64 `json:"phys"`
	App      uint64 `json:"app"`
	SelfPhys uint64 `json:"self_phys"`
	Files    uint64 `json:"files"`
	MTime    int64  `json:"mtime"`
}

type FileEntry struct {
	Path  string `json:"path"`
	Phys  uint64 `json:"phys"`
	App   uint64 `json:"app"`
	MTime int64  `json:"mtime"`
}

type ScanResult struct {
	Root       string      `json:"root"`
	ElapsedMs  float64     `json:"elapsed_ms"`
	TotalPhys  uint64      `json:"total_phys"`
	TotalApp   uint64      `json:"total_app"`
	TotalFiles uint64      `json:"total_files"`
	TotalDirs  uint64      `json:"total_dirs"`
	Errors     uint64      `json:"errors"`
	Dirs       []DirEntry  `json:"dirs"`
	LargeFiles []FileEntry `json:"large_files"`
}

type Options struct {
	MinDirBytes  uint64
	MinFileBytes uint64
	StripPrefix  string
	Threads      int
	Excludes     []string
}

// ScanPath runs the native getattrlistbulk multi-threaded scanner on rootPath.
func ScanPath(rootPath string, opts Options) (*ScanResult, error) {
	if opts.Threads <= 0 {
		opts.Threads = 12
	}
	if opts.MinDirBytes == 0 {
		opts.MinDirBytes = 20 * 1024 * 1024
	}
	if opts.MinFileBytes == 0 {
		opts.MinFileBytes = 100 * 1024 * 1024
	}

	tmp, err := os.CreateTemp("", "disklens-scan-*.json")
	if err != nil {
		return nil, fmt.Errorf("create temp scan file: %w", err)
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(tmpPath)

	cRoot := C.CString(rootPath)
	defer C.free(unsafe.Pointer(cRoot))
	cOut := C.CString(tmpPath)
	defer C.free(unsafe.Pointer(cOut))

	var cStrip *C.char
	if opts.StripPrefix != "" {
		cStrip = C.CString(opts.StripPrefix)
		defer C.free(unsafe.Pointer(cStrip))
	}

	var cExcludes **C.char
	var cExclPtrs []*C.char
	if len(opts.Excludes) > 0 {
		cExclPtrs = make([]*C.char, len(opts.Excludes))
		for i, ex := range opts.Excludes {
			cExclPtrs[i] = C.CString(ex)
			defer C.free(unsafe.Pointer(cExclPtrs[i]))
		}
		cExcludes = (**C.char)(unsafe.Pointer(&cExclPtrs[0]))
	}

	rc := C.dl_fast_scan(
		cRoot,
		cOut,
		C.uint64_t(opts.MinDirBytes),
		C.uint64_t(opts.MinFileBytes),
		cStrip,
		C.int(opts.Threads),
		cExcludes,
		C.int(len(cExclPtrs)),
	)
	if rc != 0 {
		return nil, fmt.Errorf("fast_scan(%s) failed: %w", rootPath, syscall.Errno(rc))
	}

	raw, err := os.ReadFile(tmpPath)
	if err != nil {
		return nil, fmt.Errorf("read scan output: %w", err)
	}
	var res ScanResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, fmt.Errorf("parse scan json: %w", err)
	}
	return &res, nil
}

// SystemScanOptions configures a full macOS multi-root scan.
type SystemScanOptions struct {
	HomeDir      string
	ScanExcludes []string
	MinDirBytes  uint64
	MinFileBytes uint64
	Threads      int
	OnProgress   func(msg string)
}

// ScanMacOS performs a fast, mount-safe full-disk scan across macOS standard roots
// without crossing NFS/SMB/external volumes or hydrating FileProvider cloud storage.
func ScanMacOS(opts SystemScanOptions) (*ScanResult, error) {
	t0 := time.Now()
	home := opts.HomeDir
	if home == "" {
		var err error
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, err
		}
	}
	if opts.MinDirBytes == 0 {
		opts.MinDirBytes = 20 * 1024 * 1024
	}
	if opts.MinFileBytes == 0 {
		opts.MinFileBytes = 100 * 1024 * 1024
	}
	if opts.Threads <= 0 {
		opts.Threads = 12
	}

	exclSet := make(map[string]bool)
	for _, ex := range opts.ScanExcludes {
		exclSet[filepath.Clean(expandHome(home, ex))] = true
	}
	// Always protect default macOS virtual/cloud mount traps unless explicitly removed
	defaultSkips := []string{
		filepath.Join(home, "OrbStack"),
		filepath.Join(home, "Library/CloudStorage"),
		filepath.Join(home, "Library/Mobile Documents"),
	}
	for _, s := range defaultSkips {
		exclSet[s] = true
	}

	allExcludes := make([]string, 0, len(exclSet))
	for k := range exclSet {
		allExcludes = append(allExcludes, k)
	}

	type target struct {
		label    string
		path     string
		excludes []string
	}
	targets := []target{
		{"/Applications", "/Applications", allExcludes},
		{"/Library", "/Library", allExcludes},
		{"/opt", "/opt", allExcludes},
		{"/private/var", "/private/var", allExcludes},
		{"/Users/Shared", "/Users/Shared", allExcludes},
		{"~ (excluding Library)", home, append(append([]string{}, allExcludes...), filepath.Join(home, "Library"))},
		{"~/Library", filepath.Join(home, "Library"), allExcludes},
	}

	scanTargets := make([]scanTarget, len(targets))
	for i, tg := range targets {
		scanTargets[i] = scanTarget{label: tg.label, path: tg.path, excludes: tg.excludes}
	}
	merged := scanTargetList(scanTargets, opts, ScanPath)

	// Fix home root total_phys to include ~/Library
	dirMap := make(map[string]DirEntry, len(merged.Dirs))
	for _, d := range merged.Dirs {
		dirMap[d.Path] = d
	}
	if hEntry, ok := dirMap[home]; ok {
		if libEntry, ok2 := dirMap[filepath.Join(home, "Library")]; ok2 {
			hEntry.Phys += libEntry.Phys
			hEntry.App += libEntry.App
			hEntry.Files += libEntry.Files
			dirMap[home] = hEntry
			merged.Dirs = make([]DirEntry, 0, len(dirMap))
			for _, d := range dirMap {
				merged.Dirs = append(merged.Dirs, d)
			}
			sort.Slice(merged.Dirs, func(i, j int) bool { return merged.Dirs[i].Phys > merged.Dirs[j].Phys })
		}
	}

	merged.ElapsedMs = float64(time.Since(t0).Milliseconds())
	return merged, nil
}

type scanTarget struct {
	label    string
	path     string
	excludes []string
}

func scanTargetList(targets []scanTarget, opts SystemScanOptions, scanFn func(string, Options) (*ScanResult, error)) *ScanResult {
	dirMap := make(map[string]DirEntry, 8192)
	fileMap := make(map[string]FileEntry, 512)
	merged := &ScanResult{Root: "/"}

	for _, tg := range targets {
		if _, err := os.Stat(tg.path); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				merged.Errors++
				if opts.OnProgress != nil {
					opts.OnProgress(fmt.Sprintf("Warning: cannot access %s: %v", tg.path, err))
				}
			}
			continue
		}
		if opts.OnProgress != nil {
			opts.OnProgress(fmt.Sprintf("Scanning %s ...", tg.label))
		}
		part, err := scanFn(tg.path, Options{
			MinDirBytes:  opts.MinDirBytes,
			MinFileBytes: opts.MinFileBytes,
			Threads:      opts.Threads,
			Excludes:     tg.excludes,
		})
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				merged.Errors++
				if opts.OnProgress != nil {
					opts.OnProgress(fmt.Sprintf("Warning: failed to scan %s: %v", tg.path, err))
				}
			}
			continue
		}
		merged.TotalPhys += part.TotalPhys
		merged.TotalApp += part.TotalApp
		merged.TotalFiles += part.TotalFiles
		merged.TotalDirs += part.TotalDirs
		merged.Errors += part.Errors
		for _, d := range part.Dirs {
			dirMap[d.Path] = d
		}
		for _, f := range part.LargeFiles {
			fileMap[f.Path] = f
		}
	}

	merged.Dirs = make([]DirEntry, 0, len(dirMap))
	for _, d := range dirMap {
		merged.Dirs = append(merged.Dirs, d)
	}
	sort.Slice(merged.Dirs, func(i, j int) bool { return merged.Dirs[i].Phys > merged.Dirs[j].Phys })

	merged.LargeFiles = make([]FileEntry, 0, len(fileMap))
	for _, f := range fileMap {
		merged.LargeFiles = append(merged.LargeFiles, f)
	}
	sort.Slice(merged.LargeFiles, func(i, j int) bool { return merged.LargeFiles[i].Phys > merged.LargeFiles[j].Phys })
	return merged
}

func expandHome(home, p string) string {
	if p == "~" {
		return home
	}
	if len(p) >= 2 && p[:2] == "~/" {
		return filepath.Join(home, p[2:])
	}
	return p
}
