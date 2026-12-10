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
	"strings"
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
	ScanIncludes []string
	MinDirBytes  uint64
	MinFileBytes uint64
	Threads      int
	OnProgress   func(msg string)
}

// TargetedScanOptions configures a targeted scan over explicit directories.
type TargetedScanOptions struct {
	HomeDir      string
	Paths        []string
	ScanExcludes []string
	MinDirBytes  uint64
	MinFileBytes uint64
	Threads      int
	OnProgress   func(msg string)
}

// TargetedScanResult wraps the normalized scanned targets and merged scan result.
type TargetedScanResult struct {
	Targets []string    `json:"targets"`
	Result  *ScanResult `json:"result"`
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
	home = normalizeScanPath(home, home)
	if opts.MinDirBytes == 0 {
		opts.MinDirBytes = 20 * 1024 * 1024
	}
	if opts.MinFileBytes == 0 {
		opts.MinFileBytes = 100 * 1024 * 1024
	}
	if opts.Threads <= 0 {
		opts.Threads = 12
	}

	scanTargets := buildMacOSTargets(home, opts)
	merged := scanTargetList(scanTargets, opts, ScanPath)

	// Fix home root total_phys to include ~/Library only when ~ and ~/Library were scanned separately.
	mergeHomeLibraryStats(merged, scanTargets, home, normalizeScanPath(home, filepath.Join(home, "Library")))

	merged.ElapsedMs = float64(time.Since(t0).Milliseconds())
	return merged, nil
}

// ScanTargeted scans one or more explicitly specified directories.
func ScanTargeted(opts TargetedScanOptions) (*TargetedScanResult, error) {
	t0 := time.Now()
	home := opts.HomeDir
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home != "" {
		home = normalizeScanPath(home, home)
	}

	if opts.MinDirBytes == 0 {
		opts.MinDirBytes = 1 * 1024 * 1024
	}
	if opts.MinFileBytes == 0 {
		opts.MinFileBytes = 10 * 1024 * 1024
	}
	if opts.Threads <= 0 {
		opts.Threads = 12
	}

	var rawNorms []string
	for _, raw := range opts.Paths {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		norm := normalizeScanPath(home, raw)
		info, err := os.Stat(norm)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("定向扫描路径不存在: %s", raw)
			}
			return nil, fmt.Errorf("无法访问定向扫描路径 %s: %w", raw, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("定向扫描路径不是目录: %s", raw)
		}
		rawNorms = append(rawNorms, norm)
	}
	if len(rawNorms) == 0 {
		return nil, fmt.Errorf("定向扫描路径不能为空")
	}

	// Deduplicate and prune child paths covered by a parent target.
	keptTargets := pruneContainedPaths(rawNorms)

	// Normalize excludes once.
	exclSet := make(map[string]bool, len(opts.ScanExcludes))
	for _, ex := range opts.ScanExcludes {
		ex = strings.TrimSpace(ex)
		if ex == "" {
			continue
		}
		exclSet[normalizeScanPath(home, ex)] = true
	}
	normExcludes := make([]string, 0, len(exclSet))
	for ex := range exclSet {
		normExcludes = append(normExcludes, ex)
	}
	sort.Strings(normExcludes)

	// Build scanTargets: explicit target T overrides any exclude equal to T or an ancestor of T;
	// only excludes strictly inside T remain active. Also protect against APFS Firmlink double-counting.
	scanTargets := buildTargetedScanTargets(keptTargets, normExcludes)

	sysOpts := SystemScanOptions{
		HomeDir:      home,
		MinDirBytes:  opts.MinDirBytes,
		MinFileBytes: opts.MinFileBytes,
		Threads:      opts.Threads,
		OnProgress:   opts.OnProgress,
	}
	merged := scanTargetList(scanTargets, sysOpts, ScanPath)
	if len(keptTargets) == 1 {
		merged.Root = keptTargets[0]
	}
	merged.ElapsedMs = float64(time.Since(t0).Milliseconds())
	return &TargetedScanResult{
		Targets: keptTargets,
		Result:  merged,
	}, nil
}

func buildMacOSTargets(home string, opts SystemScanOptions) []scanTarget {
	exclSet := make(map[string]bool)
	for _, ex := range opts.ScanExcludes {
		ex = strings.TrimSpace(ex)
		if ex == "" {
			continue
		}
		exclSet[normalizeScanPath(home, ex)] = true
	}
	// Always protect default macOS virtual/cloud mount traps unless explicitly removed
	defaultSkips := []string{
		filepath.Join(home, "OrbStack"),
		filepath.Join(home, "Library", "CloudStorage"),
		filepath.Join(home, "Library", "Mobile Documents"),
	}
	for _, s := range defaultSkips {
		exclSet[normalizeScanPath(home, s)] = true
	}

	allExcludes := make([]string, 0, len(exclSet))
	for k := range exclSet {
		allExcludes = append(allExcludes, k)
	}
	sort.Strings(allExcludes)

	homeLib := normalizeScanPath(home, filepath.Join(home, "Library"))
	homeExcludes := append(append([]string{}, allExcludes...), homeLib)

	type candidateTarget struct {
		label         string
		path          string
		excludes      []string
		excludeSubdir string // non-empty for ~ (which excludes ~/Library)
		order         int
	}

	rawCandidates := []candidateTarget{
		{label: "/Applications", path: normalizeScanPath(home, "/Applications"), excludes: allExcludes},
		{label: "/Library", path: normalizeScanPath(home, "/Library"), excludes: allExcludes},
		{label: "/opt", path: normalizeScanPath(home, "/opt"), excludes: allExcludes},
		{label: "/private/var", path: normalizeScanPath(home, "/private/var"), excludes: allExcludes},
		{label: "/private/tmp", path: normalizeScanPath(home, "/private/tmp"), excludes: allExcludes},
		{label: "/Users/Shared", path: normalizeScanPath(home, "/Users/Shared"), excludes: allExcludes},
		{label: "~（不含 Library）", path: home, excludes: homeExcludes, excludeSubdir: homeLib},
		{label: "~/Library", path: homeLib, excludes: allExcludes},
	}
	for _, inc := range opts.ScanIncludes {
		inc = strings.TrimSpace(inc)
		if inc == "" {
			continue
		}
		norm := normalizeScanPath(home, inc)
		rawCandidates = append(rawCandidates, candidateTarget{
			label:    inc,
			path:     norm,
			excludes: allExcludes,
		})
	}

	// Step 1: Drop any root that is itself excluded or whose ancestor is excluded.
	var active []candidateTarget
	for i, c := range rawCandidates {
		c.order = i
		if isExcludedRoot(c.path, exclSet) {
			continue
		}
		active = append(active, c)
	}

	// Step 2: Deduplicate and prune child roots covered by a broader parent root.
	// Sort by path length ascending (preserve original order on ties so default roots win).
	sort.SliceStable(active, func(i, j int) bool {
		if len(active[i].path) != len(active[j].path) {
			return len(active[i].path) < len(active[j].path)
		}
		return active[i].order < active[j].order
	})

	var kept []candidateTarget
	for _, cand := range active {
		covered := false
		for _, parent := range kept {
			if cand.path == parent.path {
				covered = true
				break
			}
			if isPathWithin(cand.path, parent.path) {
				// If parent excludes a subdir (e.g. ~ excludes ~/Library), paths inside
				// that excluded subdir are NOT covered by parent.
				if parent.excludeSubdir != "" && isPathWithin(cand.path, parent.excludeSubdir) {
					continue
				}
				covered = true
				break
			}
		}
		if !covered {
			kept = append(kept, cand)
		}
	}

	// Restore original relative order for predictable progress output.
	sort.Slice(kept, func(i, j int) bool { return kept[i].order < kept[j].order })

	targets := make([]scanTarget, len(kept))
	for i, k := range kept {
		excludes := k.excludes
		if isStrictSubpath(apfsDataVolumePath, k.path) {
			excludes = appendUniquePath(append([]string(nil), excludes...), apfsDataVolumePath)
		}
		targets[i] = scanTarget{
			label:    k.label,
			path:     k.path,
			excludes: excludes,
		}
	}
	return targets
}

const apfsDataVolumePath = "/System/Volumes/Data"

func buildTargetedScanTargets(keptTargets, normExcludes []string) []scanTarget {
	scanTargets := make([]scanTarget, 0, len(keptTargets))
	for _, tgPath := range keptTargets {
		var subExcludes []string
		for _, ex := range normExcludes {
			if isStrictSubpath(ex, tgPath) {
				subExcludes = append(subExcludes, ex)
			}
		}
		if isStrictSubpath(apfsDataVolumePath, tgPath) {
			subExcludes = appendUniquePath(subExcludes, apfsDataVolumePath)
		}
		scanTargets = append(scanTargets, scanTarget{
			label:    tgPath,
			path:     tgPath,
			excludes: subExcludes,
		})
	}
	return scanTargets
}

func appendUniquePath(list []string, p string) []string {
	for _, existing := range list {
		if existing == p {
			return list
		}
	}
	return append(list, p)
}

func hasSplitHomeAndLibrary(targets []scanTarget, home, homeLib string) bool {
	var hasSplitHome, hasLib bool
	for _, tg := range targets {
		if tg.path == home {
			for _, ex := range tg.excludes {
				if ex == homeLib {
					hasSplitHome = true
					break
				}
			}
		} else if tg.path == homeLib {
			hasLib = true
		}
	}
	return hasSplitHome && hasLib
}

func mergeHomeLibraryStats(merged *ScanResult, scanTargets []scanTarget, home, homeLib string) {
	if !hasSplitHomeAndLibrary(scanTargets, home, homeLib) {
		return
	}
	dirMap := make(map[string]DirEntry, len(merged.Dirs))
	for _, d := range merged.Dirs {
		dirMap[d.Path] = d
	}
	if hEntry, ok := dirMap[home]; ok {
		if libEntry, ok2 := dirMap[homeLib]; ok2 {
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
}

func pruneContainedPaths(paths []string) []string {
	type indexed struct {
		path  string
		order int
	}
	items := make([]indexed, len(paths))
	for i, p := range paths {
		items[i] = indexed{path: p, order: i}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if len(items[i].path) != len(items[j].path) {
			return len(items[i].path) < len(items[j].path)
		}
		return items[i].order < items[j].order
	})
	var kept []indexed
	for _, item := range items {
		covered := false
		for _, p := range kept {
			if isPathWithin(item.path, p.path) {
				covered = true
				break
			}
		}
		if !covered {
			kept = append(kept, item)
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].order < kept[j].order })
	out := make([]string, len(kept))
	for i, k := range kept {
		out[i] = k.path
	}
	return out
}

func normalizeScanPath(home, p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	expanded := expandHome(home, p)
	cleaned := filepath.Clean(expanded)
	if !filepath.IsAbs(cleaned) {
		if abs, err := filepath.Abs(cleaned); err == nil {
			cleaned = filepath.Clean(abs)
		}
	}
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(resolved)
	}
	return cleaned
}

func isPathWithin(child, parent string) bool {
	child = filepath.Clean(child)
	parent = filepath.Clean(parent)
	if child == parent {
		return true
	}
	if parent == "/" {
		return strings.HasPrefix(child, "/")
	}
	return strings.HasPrefix(child, parent+"/")
}

func isStrictSubpath(child, parent string) bool {
	child = filepath.Clean(child)
	parent = filepath.Clean(parent)
	if child == parent {
		return false
	}
	if parent == "/" {
		return strings.HasPrefix(child, "/")
	}
	return strings.HasPrefix(child, parent+"/")
}

func isExcludedRoot(targetPath string, exclSet map[string]bool) bool {
	for ex := range exclSet {
		if isPathWithin(targetPath, ex) {
			return true
		}
	}
	return false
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
					opts.OnProgress(fmt.Sprintf("警告：无法访问 %s：%v", tg.path, err))
				}
			}
			continue
		}
		if opts.OnProgress != nil {
			opts.OnProgress(fmt.Sprintf("正在扫描 %s ...", tg.label))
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
					opts.OnProgress(fmt.Sprintf("警告：扫描 %s 失败：%v", tg.path, err))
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
