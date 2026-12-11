package dossier

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/northsea4/disklens/internal/config"
	"github.com/northsea4/disklens/internal/executor"
	"github.com/northsea4/disklens/internal/macos"
	"github.com/northsea4/disklens/internal/rules"
	"github.com/northsea4/disklens/internal/scanner"
	"github.com/northsea4/disklens/internal/snapshot"
)

// Finding represents an Agent-authored semantic explanation persisted across snapshots.
type Finding struct {
	Path              string `json:"path"`
	Title             string `json:"title"`
	OwnerApp          string `json:"owner_app,omitempty"`
	Category          string `json:"category"`
	Risk              string `json:"risk"`             // safe | review | backup | redline
	ReDownloadCost    string `json:"re_download_cost"` // zero | low | high | irreplaceable
	ActionMode        string `json:"action_mode"`      // trash | backup_recommended | redline
	RecommendedAction string `json:"recommended_action"`
	Explain           string `json:"explain"`
	SuppressReview    bool   `json:"suppress_review,omitempty"`
	AnalyzedAt        string `json:"analyzed_at,omitempty"`
}

type FindingsFile struct {
	UpdatedAt string    `json:"updated_at"`
	Findings  []Finding `json:"findings"`
}

// Suspect is a privacy-safe metadata dossier entry sent to an AI Agent for identification.
type Suspect struct {
	Path            string   `json:"path"`
	EntryType       string   `json:"entry_type,omitempty"` // "dir" | "file"
	PhysGB          float64  `json:"phys_gb"`
	DeltaGB         float64  `json:"delta_gb"`
	Files           uint64   `json:"files"`
	MTime           string   `json:"mtime"`
	LocalizedName   string   `json:"localized_name,omitempty"`
	TopChildren     []string `json:"top_children"`
	MatchedAppsHint []string `json:"matched_apps_hint,omitempty"`
	SuspectedOrphan bool     `json:"suspected_orphan,omitempty"`
}

type Dossier struct {
	GeneratedAt    string   `json:"generated_at"`
	SnapshotID     string   `json:"snapshot_id"`
	Redacted       bool     `json:"redacted"`
	InstalledCount int      `json:"installed_app_count"`
	Suspects       []Suspect `json:"suspects"`
	Instructions   string   `json:"instructions"`
}

func FindingsPath(dataDir string) string {
	return filepath.Join(dataDir, "findings.json")
}

func LoadFindings(dataDir string) (map[string]Finding, error) {
	out := make(map[string]Finding)
	p := FindingsPath(dataDir)
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return nil, err
	}
	var ff FindingsFile
	if err := json.Unmarshal(raw, &ff); err != nil {
		return nil, err
	}
	for _, f := range ff.Findings {
		out[f.Path] = f
	}
	return out, nil
}

func SaveFindings(dataDir string, findings []Finding) error {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	existing, err := LoadFindings(dataDir)
	if err != nil {
		return fmt.Errorf("加载现有取证结论失败（拒绝覆盖）: %w", err)
	}
	now := time.Now().Format(time.RFC3339)
	for _, f := range findings {
		if f.AnalyzedAt == "" {
			f.AnalyzedAt = now
		}
		existing[f.Path] = f
	}
	merged := make([]Finding, 0, len(existing))
	for _, f := range existing {
		merged = append(merged, f)
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].Path < merged[j].Path })

	ff := FindingsFile{UpdatedAt: now, Findings: merged}
	raw, err := json.MarshalIndent(ff, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dataDir, ".findings.json.tmp-*")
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
	if _, err := tmp.Write(raw); err != nil {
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
	if err := os.Rename(tmpPath, FindingsPath(dataDir)); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// BuildDossier extracts top-N unexplained large directories and standalone large files
// (excluding already covered rule paths and already-cached findings) with privacy-safe metadata only.
// Optional extraRoots (e.g., user-configured scan_include paths) are treated as additional
// container roots so their direct children can enter the dossier.
func BuildDossier(snap *snapshot.Snapshot, deltas map[string]int64, covered map[string]bool, cached map[string]Finding, topN int, minBytes uint64, redact bool, extraRoots ...string) *Dossier {
	if topN <= 0 {
		topN = 25
	}
	if minBytes == 0 {
		minBytes = 200 * 1024 * 1024
	}
	home := snap.System.HomeDir
	skipRoots := map[string]bool{
		"/": true, "/Applications": true, "/Library": true, "/opt": true, "/private": true, "/private/var": true, "/private/tmp": true,
		home: true,
		filepath.Join(home, "Library"):                     true,
		filepath.Join(home, "Library/Application Support"): true,
		filepath.Join(home, "Library/Caches"):              true,
		filepath.Join(home, "Library/Containers"):          true,
		filepath.Join(home, "Library/Group Containers"):    true,
		filepath.Join(home, "dev"):                         true,
		filepath.Join(home, "Documents"):                   true,
		filepath.Join(home, "Downloads"):                   true,
	}
	effectiveExtraRoots := make([]string, 0, len(extraRoots)+len(snap.Targets))
	effectiveExtraRoots = append(effectiveExtraRoots, extraRoots...)
	if snap.EffectiveScope() == snapshot.ScopeTargeted {
		effectiveExtraRoots = append(effectiveExtraRoots, snap.Targets...)
	}
	extraParents := make(map[string]bool, len(effectiveExtraRoots)*2)
	for _, rawRoot := range effectiveExtraRoots {
		trimmed := strings.TrimSpace(rawRoot)
		if trimmed == "" {
			continue
		}
		expanded := trimmed
		if expanded == "~" {
			expanded = home
		} else if strings.HasPrefix(expanded, "~/") {
			expanded = filepath.Join(home, expanded[2:])
		}
		cleaned := filepath.Clean(expanded)
		skipRoots[cleaned] = true
		extraParents[cleaned] = true
		if norm := normalizeExtraRoot(home, rawRoot); norm != "" && norm != cleaned {
			skipRoots[norm] = true
			extraParents[norm] = true
		}
	}
	cachedIndex := buildCachedPathIndex(home, cached)
	effCovered := make(map[string]bool, len(covered)+len(cached)*2)
	for cp, ok := range covered {
		if ok {
			effCovered[cp] = true
		}
	}
	baseUser := filepath.Base(filepath.Clean(home))
	hasBaseUser := baseUser != "" && baseUser != "/" && baseUser != "."
	for raw := range cached {
		effCovered[raw] = true
		if rawExp := expandRawHome(home, raw); rawExp != "" {
			effCovered[rawExp] = true
		}
		if norm := expandAndNormalizePath(home, raw); norm != "" {
			effCovered[norm] = true
		}
		if hasBaseUser && strings.Contains(raw, "<user>") {
			unredacted := strings.ReplaceAll(raw, "<user>", baseUser)
			if rawExp := expandRawHome(home, unredacted); rawExp != "" {
				effCovered[rawExp] = true
			}
			if uNorm := expandAndNormalizePath(home, unredacted); uNorm != "" {
				effCovered[uNorm] = true
			}
		}
	}

	// Helper: check if >=70% of dir's bytes are already explained by covered descendants
	dirPhys := make(map[string]uint64, len(snap.Scan.Dirs))
	childDirsByParent := make(map[string][]string)
	for _, d := range snap.Scan.Dirs {
		dirPhys[d.Path] = d.Phys
		parent := filepath.Dir(d.Path)
		if parent != d.Path {
			childDirsByParent[parent] = append(childDirsByParent[parent], filepath.Base(d.Path))
		}
	}
	isMostlyCovered := func(dirPath string, total uint64) bool {
		if total == 0 {
			return true
		}
		prefix := dirPath + "/"
		var cov uint64
		// Sum top-most covered descendants under dirPath
		var desc []string
		for cp := range effCovered {
			if strings.HasPrefix(cp, prefix) {
				desc = append(desc, cp)
			}
		}
		sort.Strings(desc)
		var kept []string
		for _, dp := range desc {
			nested := false
			for _, k := range kept {
				if strings.HasPrefix(dp, k+"/") {
					nested = true
					break
				}
			}
			if !nested {
				kept = append(kept, dp)
				cov += dirPhys[dp]
			}
		}
		return float64(cov)/float64(total) >= 0.70
	}

	// Pick candidate directories and standalone large files at actionable granularity
	// (e.g. direct children of ~/Library/*, ~, ~/Downloads, ~/Documents, ~/dev/*, /private/tmp, /opt)
	type candidate struct {
		path      string
		phys      uint64
		files     uint64
		mtime     int64
		entryType string
	}
	var cands []candidate
	for _, d := range snap.Scan.Dirs {
		if d.Phys < minBytes || skipRoots[d.Path] || effCovered[d.Path] {
			continue
		}
		if isInstalledAppBundle(home, d.Path) {
			continue
		}
		if !isActionableGranularity(home, d.Path, extraParents) {
			continue
		}
		if isMostlyCovered(d.Path, d.Phys) {
			continue
		}
		if isCachedPath(home, d.Path, cachedIndex) {
			continue
		}
		cands = append(cands, candidate{
			path:      d.Path,
			phys:      d.Phys,
			files:     d.Files,
			mtime:     d.MTime,
			entryType: "dir",
		})
	}
	for _, f := range snap.Scan.LargeFiles {
		if f.Phys < minBytes || isCoveredOrAncestorCovered(f.Path, effCovered) {
			continue
		}
		if !isActionableGranularity(home, f.Path, extraParents) {
			continue
		}
		if isCachedPath(home, f.Path, cachedIndex) {
			continue
		}
		cands = append(cands, candidate{
			path:      f.Path,
			phys:      f.Phys,
			files:     1,
			mtime:     f.MTime,
			entryType: "file",
		})
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].phys != cands[j].phys {
			return cands[i].phys > cands[j].phys
		}
		return cands[i].path < cands[j].path
	})
	if len(cands) > topN {
		cands = cands[:topN]
	}

	suspects := make([]Suspect, 0, len(cands))
	for _, c := range cands {
		rel := contractHome(home, c.path)
		dispPath := rel
		if redact {
			dispPath = redactUsername(home, dispPath)
		}
		baseName := filepath.Base(c.path)
		if c.entryType == "file" {
			hints := fuzzyMatchApps(baseName, "", snap.System.InstalledApps)
			suspects = append(suspects, Suspect{
				Path:            dispPath,
				EntryType:       "file",
				PhysGB:          float64(int(float64(c.phys)/(1<<30)*100+0.5)) / 100.0,
				DeltaGB:         float64(int(float64(deltas[c.path])/(1<<30)*100+0.5)) / 100.0,
				Files:           1,
				MTime:           time.Unix(c.mtime, 0).Format("2006-01-02"),
				TopChildren:     []string{},
				MatchedAppsHint: hints,
				SuspectedOrphan: false,
			})
			continue
		}
		topChildren := listTopChildren(c.path, 10)
		loc := ""
		if filepath.Dir(c.path) == filepath.Join(home, "Library/Containers") {
			loc = snap.System.ContainerNames[baseName]
			if loc == "" {
				loc = macos.DisplayName(c.path)
			}
		}
		childDirs := collectDirectChildDirNames(c.path, childDirsByParent[c.path], topChildren)
		hints := fuzzyMatchAppsWithChildren(baseName, loc, childDirs, snap.System.InstalledApps)
		suspectedOrphan := len(hints) == 0 &&
			(snap.EffectiveScope() != snapshot.ScopeTargeted || len(snap.System.InstalledApps) > 0) &&
			strings.HasPrefix(c.path, filepath.Join(home, "Library")+"/") &&
			!isSystemLibraryEntry(baseName)
		suspects = append(suspects, Suspect{
			Path:            dispPath,
			EntryType:       "dir",
			PhysGB:          float64(int(float64(c.phys)/(1<<30)*100+0.5)) / 100.0,
			DeltaGB:         float64(int(float64(deltas[c.path])/(1<<30)*100+0.5)) / 100.0,
			Files:           c.files,
			MTime:           time.Unix(c.mtime, 0).Format("2006-01-02"),
			LocalizedName:   loc,
			TopChildren:     topChildren,
			MatchedAppsHint: hints,
			SuspectedOrphan: suspectedOrphan,
		})
	}

	return &Dossier{
		GeneratedAt:    time.Now().Format(time.RFC3339),
		SnapshotID:     snap.ID,
		Redacted:       redact,
		InstalledCount: len(snap.System.InstalledApps),
		Suspects:       suspects,
		Instructions:   "Analyze each suspect directory or large standalone file using only its metadata and return a JSON array of Finding objects for `disklens import-findings`. Do NOT write normal active `/Applications/*.app` bundles or standard core toolchains as `review` + `keep` cards into `findings.json`; if you only want to suppress a directory from reappearing in future dossiers without creating a review card, set `\"suppress_review\": true`.",
	}
}

func expandRawHome(home, p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~" {
		p = home
	} else if strings.HasPrefix(p, "~/") {
		p = filepath.Join(home, p[2:])
	}
	return filepath.Clean(p)
}

func isInstalledAppBundle(home, p string) bool {
	clean := filepath.Clean(p)
	if !strings.HasSuffix(strings.ToLower(clean), ".app") {
		return false
	}
	parent := filepath.Dir(clean)
	if parent == "/Applications" || filepath.Dir(parent) == "/Applications" {
		return true
	}
	if home != "" {
		userApps := filepath.Join(filepath.Clean(home), "Applications")
		if parent == userApps || filepath.Dir(parent) == userApps {
			return true
		}
	}
	return false
}

func isSystemLibraryEntry(name string) bool {
	fl := strings.ToLower(strings.TrimSpace(name))
	return strings.HasPrefix(fl, "com.apple.") ||
		strings.HasPrefix(fl, "group.com.apple.") ||
		fl == "apple" ||
		fl == "cloudkit" ||
		fl == "crashreporter" ||
		fl == "mobilesync"
}

func collectDirectChildDirNames(dirPath string, snapChildren, topChildren []string) []string {
	seen := make(map[string]bool, len(snapChildren)+len(topChildren))
	var out []string
	add := func(name string) {
		name = strings.TrimSuffix(strings.TrimSpace(name), "/")
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	for _, c := range snapChildren {
		add(c)
	}
	for _, tc := range topChildren {
		if strings.HasSuffix(tc, "/") {
			add(tc)
		}
	}
	return out
}

func normalizeMacOSAlias(p string) string {
	p = filepath.Clean(p)
	if p == "/tmp" || strings.HasPrefix(p, "/tmp/") {
		return "/private" + p
	}
	if p == "/var" || strings.HasPrefix(p, "/var/") {
		return "/private" + p
	}
	return p
}

func expandAndNormalizePath(home, p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~" {
		p = home
	} else if strings.HasPrefix(p, "~/") {
		p = filepath.Join(home, p[2:])
	}
	return normalizeMacOSAlias(p)
}

func normalizeExtraRoot(home, p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if p == "~" {
		p = home
	} else if strings.HasPrefix(p, "~/") {
		p = filepath.Join(home, p[2:])
	}
	cleaned := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return normalizeMacOSAlias(resolved)
	}
	return normalizeMacOSAlias(cleaned)
}

func buildCachedPathIndex(home string, cached map[string]Finding) map[string]bool {
	if len(cached) == 0 {
		return nil
	}
	idx := make(map[string]bool, len(cached)*3)
	baseUser := filepath.Base(filepath.Clean(home))
	hasBaseUser := baseUser != "" && baseUser != "/" && baseUser != "."
	for raw := range cached {
		idx[raw] = true
		norm := expandAndNormalizePath(home, raw)
		if norm != "" {
			idx[norm] = true
			idx[contractHome(home, norm)] = true
		}
		if hasBaseUser && strings.Contains(raw, "<user>") {
			unredacted := strings.ReplaceAll(raw, "<user>", baseUser)
			uNorm := expandAndNormalizePath(home, unredacted)
			if uNorm != "" {
				idx[uNorm] = true
				idx[contractHome(home, uNorm)] = true
			}
		}
	}
	return idx
}

func isCachedPath(home, absPath string, cachedIndex map[string]bool) bool {
	if len(cachedIndex) == 0 {
		return false
	}
	norm := normalizeMacOSAlias(absPath)
	if cachedIndex[absPath] || cachedIndex[norm] {
		return true
	}
	cPath := contractHome(home, norm)
	if cachedIndex[cPath] {
		return true
	}
	if rPath := redactUsername(home, cPath); rPath != cPath {
		if cachedIndex[rPath] {
			return true
		}
	}
	return false
}

func isCoveredOrAncestorCovered(p string, covered map[string]bool) bool {
	if len(covered) == 0 {
		return false
	}
	cur := filepath.Clean(p)
	for {
		if covered[cur] {
			return true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return false
}

func isActionableGranularity(home, p string, extraParents map[string]bool) bool {
	parent := filepath.Dir(p)
	if extraParents[parent] {
		return true
	}
	actionableParents := map[string]bool{
		home: true,
		filepath.Join(home, "Library/Application Support"): true,
		filepath.Join(home, "Library/Caches"):              true,
		filepath.Join(home, "Library/Containers"):          true,
		filepath.Join(home, "Library/Group Containers"):    true,
		filepath.Join(home, "Downloads"):                   true,
		filepath.Join(home, "Documents"):                   true,
		"/Applications":                                    true,
		"/opt":                                             true,
		"/private/tmp":                                     true,
	}
	if actionableParents[parent] {
		return true
	}
	// Also depth-2 under ~/dev (e.g., ~/dev/example-db/data)
	devPrefix := filepath.Join(home, "dev") + "/"
	if strings.HasPrefix(p, devPrefix) {
		rest := p[len(devPrefix):]
		return strings.Count(rest, "/") == 1
	}
	return false
}

func listTopChildren(dir string, limit int) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if name == ".DS_Store" {
			continue
		}
		if e.IsDir() {
			name += "/"
		}
		names = append(names, name)
		if len(names) >= limit {
			break
		}
	}
	return names
}

func compactAppToken(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimSuffix(s, ".app")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == ' ' || r == '-' || r == '_' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isGenericBundleSegment(seg string) bool {
	switch seg {
	case "com", "org", "net", "edu", "gov", "dev", "app", "mac", "macos", "osx",
		"desktop", "client", "helper", "agent", "service", "daemon",
		"inc", "llc", "ltd", "corp", "labs", "studio", "tech", "software",
		"mobile", "lite", "free", "beta", "test", "main", "core", "base",
		"data", "sync", "cloud", "local", "system", "group", "team",
		"tools", "tool", "utils", "util", "electron", "browser", "viewer",
		"editor", "player", "manager", "launcher", "updater", "installer",
		"widget", "extension", "plugin", "share":
		return true
	}
	return false
}

func fuzzyMatchAppsWithChildren(folderName, localized string, childDirs []string, apps []macos.InstalledApp) []string {
	hits := fuzzyMatchApps(folderName, localized, apps)
	if len(hits) >= 3 || len(childDirs) == 0 {
		return hits
	}
	seen := make(map[string]bool, len(hits))
	for _, h := range hits {
		seen[h] = true
	}
	for _, child := range childDirs {
		for _, h := range fuzzyMatchApps(child, "", apps) {
			if seen[h] {
				continue
			}
			seen[h] = true
			hits = append(hits, h)
			if len(hits) >= 3 {
				return hits
			}
		}
	}
	return hits
}

func fuzzyMatchApps(folderName, localized string, apps []macos.InstalledApp) []string {
	fl := strings.ToLower(strings.TrimSpace(folderName))
	ll := strings.ToLower(strings.TrimSpace(localized))
	cfl := compactAppToken(fl)
	cll := compactAppToken(ll)
	var hits []string
	for _, a := range apps {
		nl := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(a.Name), ".app"))
		dl := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(a.DisplayName), ".app"))
		bl := strings.ToLower(strings.TrimSpace(a.BundleID))
		cnl := compactAppToken(nl)
		cdl := compactAppToken(dl)

		matched := false
		if fl != "" && (fl == nl || fl == dl || fl == bl) {
			matched = true
		} else if cfl != "" && (cfl == cnl || (cdl != "" && cfl == cdl)) {
			matched = true
		} else if ll != "" && (ll == nl || ll == dl || (cll != "" && (cll == cnl || (cdl != "" && cll == cdl)))) {
			matched = true
		} else if (len(nl) >= 4 && strings.Contains(fl, nl)) || (len(fl) >= 4 && len(nl) >= 4 && strings.Contains(nl, fl)) {
			matched = true
		} else if (len(dl) >= 4 && strings.Contains(fl, dl)) || (len(fl) >= 4 && len(dl) >= 4 && strings.Contains(dl, fl)) {
			matched = true
		} else if (len(bl) >= 5 && strings.Contains(fl, bl)) || (len(fl) >= 5 && len(bl) >= 5 && strings.Contains(bl, fl)) {
			matched = true
		} else if len(cfl) >= 4 {
			if (len(cnl) >= 4 && (strings.Contains(cfl, cnl) || strings.Contains(cnl, cfl))) ||
				(len(cdl) >= 4 && (strings.Contains(cfl, cdl) || strings.Contains(cdl, cfl))) {
				matched = true
			} else if bl != "" {
				parts := strings.Split(bl, ".")
				for i := 1; i < len(parts); i++ {
					seg := compactAppToken(parts[i])
					if len(seg) >= 4 && !isGenericBundleSegment(seg) && (cfl == seg || strings.Contains(cfl, seg) || strings.Contains(seg, cfl)) {
						matched = true
						break
					}
				}
			}
		}

		if matched {
			hits = append(hits, a.Name)
			if len(hits) >= 3 {
				break
			}
		}
	}
	return hits
}

func contractHome(home, p string) string {
	if strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}

func redactUsername(home, p string) string {
	cleanHome := filepath.Clean(home)
	if cleanHome != "" && cleanHome != "/" {
		p = strings.ReplaceAll(p, cleanHome+"/", "~/")
		base := filepath.Base(cleanHome)
		switch base {
		case "", ".", "/", "Library", "Applications", "Documents", "Downloads", "Desktop", "dev", "Projects", "Code", "workspace":
			return p
		}
		segs := strings.Split(p, "/")
		for i, seg := range segs {
			if seg == base && !(i == 0 && seg == "~") {
				segs[i] = "<user>"
			}
		}
		p = strings.Join(segs, "/")
	}
	return p
}

// MergeFindings overlays cached Agent findings onto existing ReviewItems (or adds new ones),
// evaluates review ignore & bloat watchdog status, and sorts items descending by PhysBytes.
func MergeFindings(items []rules.ReviewItem, snap *snapshot.Snapshot, deltas map[string]int64, cfg *config.Config, cached map[string]Finding) []rules.ReviewItem {
	if snap == nil {
		return items
	}
	home := snap.System.HomeDir
	if len(cached) > 0 {
		dirMap := make(map[string]scanner.DirEntry, len(snap.Scan.Dirs)*2)
		for _, d := range snap.Scan.Dirs {
			dirMap[d.Path] = d
		}
		for _, d := range snap.Scan.Dirs {
			if norm := normalizeMacOSAlias(d.Path); norm != d.Path {
				if _, exists := dirMap[norm]; !exists {
					dirMap[norm] = d
				}
			}
		}
		fileMap := make(map[string]scanner.FileEntry, len(snap.Scan.LargeFiles)*2)
		for _, lf := range snap.Scan.LargeFiles {
			fileMap[lf.Path] = lf
		}
		for _, lf := range snap.Scan.LargeFiles {
			if norm := normalizeMacOSAlias(lf.Path); norm != lf.Path {
				if _, exists := fileMap[norm]; !exists {
					fileMap[norm] = lf
				}
			}
		}

		idxByPath := make(map[string]int, len(items)*4)
		seenIDs := make(map[string]bool, len(items)+len(cached))
		registerIdx := func(p string, idx int) {
			if p == "" {
				return
			}
			idxByPath[p] = idx
			if norm := expandAndNormalizePath(home, p); norm != "" {
				idxByPath[norm] = idx
				idxByPath[contractHome(home, norm)] = idx
			}
		}
		for i, it := range items {
			seenIDs[it.ID] = true
			registerIdx(it.DisplayPath, i)
			for _, p := range it.Paths {
				registerIdx(p, i)
			}
		}

		paths := make([]string, 0, len(cached))
		for p := range cached {
			paths = append(paths, p)
		}
		sort.Strings(paths)

		lookupMetrics := func(candidateAbs string) (phys uint64, files uint64, mtime int64, matchedAbs string, ok bool) {
			if d, found := dirMap[candidateAbs]; found && d.Phys > 0 {
				return d.Phys, d.Files, d.MTime, d.Path, true
			}
			if lf, found := fileMap[candidateAbs]; found && lf.Phys > 0 {
				return lf.Phys, 1, lf.MTime, lf.Path, true
			}
			norm := normalizeMacOSAlias(candidateAbs)
			if norm != candidateAbs {
				if d, found := dirMap[norm]; found && d.Phys > 0 {
					return d.Phys, d.Files, d.MTime, d.Path, true
				}
				if lf, found := fileMap[norm]; found && lf.Phys > 0 {
					return lf.Phys, 1, lf.MTime, lf.Path, true
				}
			}
			return 0, 0, 0, "", false
		}

		findExistingIdx := func(raw string) (int, bool) {
			if idx, ok := idxByPath[raw]; ok {
				return idx, true
			}
			if norm := expandAndNormalizePath(home, raw); norm != "" {
				if idx, ok := idxByPath[norm]; ok {
					return idx, true
				}
				if idx, ok := idxByPath[contractHome(home, norm)]; ok {
					return idx, true
				}
			}
			if strings.Contains(raw, "<user>") {
				if baseUser := filepath.Base(filepath.Clean(home)); baseUser != "" && baseUser != "/" && baseUser != "." {
					unredacted := strings.ReplaceAll(raw, "<user>", baseUser)
					if idx, ok := idxByPath[unredacted]; ok {
						return idx, true
					}
					if uNorm := expandAndNormalizePath(home, unredacted); uNorm != "" {
						if idx, ok := idxByPath[uNorm]; ok {
							return idx, true
						}
						if idx, ok := idxByPath[contractHome(home, uNorm)]; ok {
							return idx, true
						}
					}
				}
			}
			return 0, false
		}

		baseUser := filepath.Base(filepath.Clean(home))
		hasBaseUser := baseUser != "" && baseUser != "/" && baseUser != "."

		suppressedIdx := make(map[int]bool)
		suppressedPaths := make(map[string]bool)
		addSuppressedVariants := func(raw string) {
			if raw == "" {
				return
			}
			suppressedPaths[raw] = true
			if rawExp := expandRawHome(home, raw); rawExp != "" {
				suppressedPaths[rawExp] = true
				suppressedPaths[contractHome(home, rawExp)] = true
			}
			if norm := expandAndNormalizePath(home, raw); norm != "" {
				suppressedPaths[norm] = true
				cNorm := contractHome(home, norm)
				suppressedPaths[cNorm] = true
				if rNorm := redactUsername(home, cNorm); rNorm != cNorm {
					suppressedPaths[rNorm] = true
				}
			}
			if hasBaseUser && strings.Contains(raw, "<user>") {
				unredacted := strings.ReplaceAll(raw, "<user>", baseUser)
				suppressedPaths[unredacted] = true
				if rawExp := expandRawHome(home, unredacted); rawExp != "" {
					suppressedPaths[rawExp] = true
					suppressedPaths[contractHome(home, rawExp)] = true
				}
				if uNorm := expandAndNormalizePath(home, unredacted); uNorm != "" {
					suppressedPaths[uNorm] = true
					suppressedPaths[contractHome(home, uNorm)] = true
				}
			}
		}
		isSuppressedPath := func(raw string) bool {
			if len(suppressedPaths) == 0 || raw == "" {
				return false
			}
			if suppressedPaths[raw] {
				return true
			}
			if rawExp := expandRawHome(home, raw); rawExp != "" {
				if suppressedPaths[rawExp] || suppressedPaths[contractHome(home, rawExp)] {
					return true
				}
			}
			if norm := expandAndNormalizePath(home, raw); norm != "" {
				cNorm := contractHome(home, norm)
				if suppressedPaths[norm] || suppressedPaths[cNorm] {
					return true
				}
				if rNorm := redactUsername(home, cNorm); rNorm != cNorm && suppressedPaths[rNorm] {
					return true
				}
			}
			if hasBaseUser && strings.Contains(raw, "<user>") {
				unredacted := strings.ReplaceAll(raw, "<user>", baseUser)
				if suppressedPaths[unredacted] {
					return true
				}
				if rawExp := expandRawHome(home, unredacted); rawExp != "" {
					if suppressedPaths[rawExp] || suppressedPaths[contractHome(home, rawExp)] {
						return true
					}
				}
				if uNorm := expandAndNormalizePath(home, unredacted); uNorm != "" {
					if suppressedPaths[uNorm] || suppressedPaths[contractHome(home, uNorm)] {
						return true
					}
				}
			}
			return false
		}
		markSuppressedExisting := func(idx int) {
			if items[idx].Source == "orphan" || items[idx].Source == "agent" {
				suppressedIdx[idx] = true
				addSuppressedVariants(items[idx].DisplayPath)
				for _, p := range items[idx].Paths {
					addSuppressedVariants(p)
				}
			}
		}

		// Pre-pass: collect all SuppressReview paths across aliases before creating/enriching cards,
		// so alias ordering (e.g. "/Users/..." vs "~/..." or "/tmp/..." vs "/private/tmp/...") never resurrects a card.
		for _, path := range paths {
			if !cached[path].SuppressReview {
				continue
			}
			addSuppressedVariants(path)
			if idx, exists := findExistingIdx(path); exists {
				markSuppressedExisting(idx)
			}
			abs := expandAndNormalizePath(home, path)
			_, _, _, matchedAbs, ok := lookupMetrics(abs)
			if !ok && hasBaseUser && strings.Contains(path, "<user>") {
				unredacted := strings.ReplaceAll(path, "<user>", baseUser)
				uAbs := expandAndNormalizePath(home, unredacted)
				if _, _, _, mAbs2, ok2 := lookupMetrics(uAbs); ok2 {
					matchedAbs, ok = mAbs2, true
				}
			}
			if ok && matchedAbs != "" {
				dispPath := contractHome(home, matchedAbs)
				addSuppressedVariants(matchedAbs)
				addSuppressedVariants(dispPath)
				if idx, exists := findExistingIdx(matchedAbs); exists {
					markSuppressedExisting(idx)
				}
				if idx, exists := findExistingIdx(dispPath); exists {
					markSuppressedExisting(idx)
				}
			}
		}

		for _, path := range paths {
			f := cached[path]
			if f.SuppressReview || isSuppressedPath(path) {
				continue
			}
			if idx, exists := findExistingIdx(path); exists {
				if suppressedIdx[idx] {
					continue
				}
				// Enrich suspected-orphan / generic items with Agent explanation
				if items[idx].Source == "orphan" {
					items[idx].Title = f.Title
					if f.Category != "" {
						items[idx].Category = f.Category
					}
					items[idx].Explain = f.Explain
					items[idx].Risk = f.Risk
					items[idx].ReDownloadCost = f.ReDownloadCost
					items[idx].ActionMode = f.ActionMode
					items[idx].DefaultAction = f.RecommendedAction
					items[idx].Source = "agent"
					rules.ApplyIgnore(cfg, home, &items[idx])
				}
				continue
			}
			abs := expandAndNormalizePath(home, path)
			phys, files, mtime, matchedAbs, ok := lookupMetrics(abs)
			if !ok && hasBaseUser && strings.Contains(path, "<user>") {
				unredacted := strings.ReplaceAll(path, "<user>", baseUser)
				uAbs := expandAndNormalizePath(home, unredacted)
				if p2, f2, m2, mAbs2, ok2 := lookupMetrics(uAbs); ok2 {
					phys, files, mtime, matchedAbs, ok = p2, f2, m2, mAbs2, true
				}
			}
			if !ok || phys == 0 {
				continue
			}
			abs = matchedAbs
			dispPath := contractHome(home, abs)
			if isSuppressedPath(abs) || isSuppressedPath(dispPath) {
				continue
			}
			if _, exists := findExistingIdx(abs); exists {
				continue
			}
			if _, exists := findExistingIdx(dispPath); exists {
				continue
			}
			sum := sha256.Sum256([]byte(dispPath))
			itemID := fmt.Sprintf("agent-%x-%s", sum[:4], strings.ReplaceAll(strings.TrimPrefix(dispPath, "~/"), "/", "_"))
			if seenIDs[itemID] {
				continue
			}
			it := rules.ReviewItem{
				ID:             itemID,
				Source:         "agent",
				Title:          f.Title,
				Category:       f.Category,
				Risk:           f.Risk,
				ReDownloadCost: f.ReDownloadCost,
				ActionMode:     f.ActionMode,
				DefaultAction:  f.RecommendedAction,
				DisplayPath:    dispPath,
				Paths:          []string{dispPath},
				Explain:        f.Explain,
				PhysBytes:      phys,
				DeltaBytes:     deltas[abs],
				Files:          files,
				MTime:          time.Unix(mtime, 0).Format("2006-01-02"),
			}
			rules.ApplyIgnore(cfg, home, &it)
			items = append(items, it)
			newIdx := len(items) - 1
			seenIDs[it.ID] = true
			registerIdx(abs, newIdx)
			registerIdx(dispPath, newIdx)
		}
		if len(suppressedIdx) > 0 {
			filtered := make([]rules.ReviewItem, 0, len(items)-len(suppressedIdx))
			for i, it := range items {
				if suppressedIdx[i] {
					continue
				}
				filtered = append(filtered, it)
			}
			items = filtered
		}
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].PhysBytes != items[j].PhysBytes {
			return items[i].PhysBytes > items[j].PhysBytes
		}
		return items[i].ID < items[j].ID
	})
	return items
}

// AppendTargetedCandidates appends unclassified direct child directories and standalone large files
// under snap.Targets as reviewable cards when snap is a targeted snapshot.
// Existing items (builtin/artifact/orphan/agent) and cached suppress_review paths are never duplicated.
func AppendTargetedCandidates(items []rules.ReviewItem, snap *snapshot.Snapshot, deltas map[string]int64, cfg *config.Config, cached map[string]Finding, maxCandidates int) []rules.ReviewItem {
	if snap == nil || snap.EffectiveScope() != snapshot.ScopeTargeted {
		return items
	}
	if maxCandidates <= 0 {
		maxCandidates = 50
	}
	home := snap.System.HomeDir

	// Build normalized target root set (both raw cleaned and symlink/macOS-alias normalized).
	targetRoots := make(map[string]bool, len(snap.Targets)*3)
	for _, rawTarget := range snap.Targets {
		trimmed := strings.TrimSpace(rawTarget)
		if trimmed == "" {
			continue
		}
		if rawExp := expandRawHome(home, trimmed); rawExp != "" {
			targetRoots[rawExp] = true
		}
		if norm := expandAndNormalizePath(home, trimmed); norm != "" {
			targetRoots[norm] = true
		}
		if resolved := normalizeExtraRoot(home, trimmed); resolved != "" {
			targetRoots[resolved] = true
		}
	}
	if len(targetRoots) == 0 {
		return items
	}

	isTargetRoot := func(p string) bool {
		cleaned := filepath.Clean(p)
		if targetRoots[cleaned] {
			return true
		}
		return targetRoots[normalizeMacOSAlias(cleaned)]
	}
	isDirectChildOfTarget := func(p string) bool {
		cleaned := filepath.Clean(p)
		if isTargetRoot(cleaned) {
			return false
		}
		parent := filepath.Dir(cleaned)
		if parent == cleaned {
			return false
		}
		if targetRoots[parent] {
			return true
		}
		return targetRoots[normalizeMacOSAlias(parent)]
	}

	baseUser := filepath.Base(filepath.Clean(home))
	hasBaseUser := baseUser != "" && baseUser != "/" && baseUser != "."

	addPathVariants := func(set map[string]bool, raw string) {
		if raw == "" {
			return
		}
		set[raw] = true
		if rawExp := expandRawHome(home, raw); rawExp != "" {
			set[rawExp] = true
			set[contractHome(home, rawExp)] = true
		}
		if norm := expandAndNormalizePath(home, raw); norm != "" {
			set[norm] = true
			cNorm := contractHome(home, norm)
			set[cNorm] = true
			if rNorm := redactUsername(home, cNorm); rNorm != cNorm {
				set[rNorm] = true
			}
		}
		if hasBaseUser && strings.Contains(raw, "<user>") {
			unredacted := strings.ReplaceAll(raw, "<user>", baseUser)
			set[unredacted] = true
			if rawExp := expandRawHome(home, unredacted); rawExp != "" {
				set[rawExp] = true
				set[contractHome(home, rawExp)] = true
			}
			if uNorm := expandAndNormalizePath(home, unredacted); uNorm != "" {
				set[uNorm] = true
				set[contractHome(home, uNorm)] = true
			}
		}
	}

	inPathSet := func(set map[string]bool, raw string) bool {
		if len(set) == 0 || raw == "" {
			return false
		}
		if set[raw] {
			return true
		}
		if rawExp := expandRawHome(home, raw); rawExp != "" {
			if set[rawExp] || set[contractHome(home, rawExp)] {
				return true
			}
		}
		if norm := expandAndNormalizePath(home, raw); norm != "" {
			cNorm := contractHome(home, norm)
			if set[norm] || set[cNorm] {
				return true
			}
			if rNorm := redactUsername(home, cNorm); rNorm != cNorm && set[rNorm] {
				return true
			}
		}
		return false
	}

	coveredPaths := make(map[string]bool, len(items)*4)
	seenIDs := make(map[string]bool, len(items)+maxCandidates)
	for _, it := range items {
		seenIDs[it.ID] = true
		addPathVariants(coveredPaths, it.DisplayPath)
		for _, p := range it.Paths {
			addPathVariants(coveredPaths, p)
		}
	}

	suppressedPaths := make(map[string]bool)
	for raw, f := range cached {
		if f.SuppressReview {
			addPathVariants(suppressedPaths, raw)
		}
	}

	type targetedCand struct {
		path      string
		phys      uint64
		files     uint64
		mtime     int64
		entryType string
	}
	seenCandPath := make(map[string]bool)
	var cands []targetedCand

	for _, d := range snap.Scan.Dirs {
		if d.Phys == 0 || !isDirectChildOfTarget(d.Path) {
			continue
		}
		norm := normalizeMacOSAlias(d.Path)
		if seenCandPath[norm] || inPathSet(coveredPaths, d.Path) || inPathSet(suppressedPaths, d.Path) {
			continue
		}
		seenCandPath[norm] = true
		cands = append(cands, targetedCand{
			path:      d.Path,
			phys:      d.Phys,
			files:     d.Files,
			mtime:     d.MTime,
			entryType: "dir",
		})
	}
	for _, f := range snap.Scan.LargeFiles {
		if f.Phys == 0 || !isDirectChildOfTarget(f.Path) {
			continue
		}
		norm := normalizeMacOSAlias(f.Path)
		if seenCandPath[norm] || inPathSet(coveredPaths, f.Path) || inPathSet(suppressedPaths, f.Path) {
			continue
		}
		seenCandPath[norm] = true
		cands = append(cands, targetedCand{
			path:      f.Path,
			phys:      f.Phys,
			files:     1,
			mtime:     f.MTime,
			entryType: "file",
		})
	}

	if len(cands) == 0 {
		return items
	}

	sort.Slice(cands, func(i, j int) bool {
		if cands[i].phys != cands[j].phys {
			return cands[i].phys > cands[j].phys
		}
		return cands[i].path < cands[j].path
	})
	if len(cands) > maxCandidates {
		cands = cands[:maxCandidates]
	}

	const explainText = "定向扫描发现的未归类条目，尚未匹配内置规则或 AI 取证结论；可直接审核决定或通过 disklens dossier 交由 AI 补充语义分析。"

	for _, c := range cands {
		dispPath := contractHome(home, c.path)
		sum := sha256.Sum256([]byte(dispPath))
		itemID := fmt.Sprintf("targeted-%x-%s", sum[:4], strings.ReplaceAll(strings.TrimPrefix(dispPath, "~/"), "/", "_"))
		if seenIDs[itemID] {
			continue
		}
		category := "定向扫描 · 目录"
		if c.entryType == "file" {
			category = "定向扫描 · 大文件"
		}
		risk := "review"
		actionMode := "trash"
		if executor.CheckRedline(home, c.path) != nil {
			risk = "redline"
			actionMode = "redline"
		}
		mtimeStr := "-"
		if c.mtime > 0 {
			mtimeStr = time.Unix(c.mtime, 0).Format("2006-01-02")
		}
		it := rules.ReviewItem{
			ID:             itemID,
			Source:         "targeted",
			Title:          filepath.Base(c.path),
			Category:       category,
			Risk:           risk,
			ReDownloadCost: "low",
			ActionMode:     actionMode,
			DefaultAction:  "keep",
			DisplayPath:    dispPath,
			Paths:          []string{dispPath},
			Explain:        explainText,
			PhysBytes:      c.phys,
			DeltaBytes:     deltas[c.path],
			Files:          c.files,
			MTime:          mtimeStr,
		}
		rules.ApplyIgnore(cfg, home, &it)
		items = append(items, it)
		seenIDs[it.ID] = true
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].PhysBytes != items[j].PhysBytes {
			return items[i].PhysBytes > items[j].PhysBytes
		}
		return items[i].ID < items[j].ID
	})
	return items
}
