package rules

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/northsea4/disklens/internal/config"
	"github.com/northsea4/disklens/internal/scanner"
	"github.com/northsea4/disklens/internal/snapshot"
	"gopkg.in/yaml.v3"
)

//go:embed builtin/*.yaml
var builtinFS embed.FS

type Rule struct {
	ID             string   `yaml:"id"`
	Title          string   `yaml:"title"`
	Category       string   `yaml:"category"`
	Risk           string   `yaml:"risk"`             // safe | review | backup | redline
	ReDownloadCost string   `yaml:"re_download_cost"` // zero | low | high | irreplaceable
	ActionMode     string   `yaml:"action_mode"`      // trash | cli_direct | backup_recommended | redline
	DefaultAction  string   `yaml:"default_action"`   // keep | trash | backup_then_trash | command
	Paths          []string `yaml:"paths"`
	Preserve       []string `yaml:"preserve,omitempty"`
	Command        string   `yaml:"command,omitempty"`
	ProcessCheck   []string `yaml:"process_check,omitempty"`
	MinBytes       uint64   `yaml:"min_bytes,omitempty"`
	Explain        string   `yaml:"explain"`
}

type ruleFile struct {
	Rules []Rule `yaml:"rules"`
}

// ReviewItem is a concrete evaluated candidate shown in the UI and CLI.
type ReviewItem struct {
	ID              string   `json:"id"`
	RuleID          string   `json:"rule_id,omitempty"`
	Source          string   `json:"source"` // builtin | artifact | orphan | agent | targeted
	Title           string   `json:"title"`
	Category        string   `json:"category"`
	Risk            string   `json:"risk"`
	ReDownloadCost  string   `json:"re_download_cost"`
	ActionMode      string   `json:"action_mode"`
	DefaultAction   string   `json:"default_action"`
	DisplayPath     string   `json:"path"`
	Paths           []string `json:"paths,omitempty"`
	Command         string   `json:"command,omitempty"`
	Explain         string   `json:"explain"`
	LocalizedName   string   `json:"localized_name,omitempty"`
	RunningWarnings []string `json:"running_warnings,omitempty"`
	PhysBytes       uint64   `json:"phys_bytes"`
	DeltaBytes      int64    `json:"delta_bytes"`
	Files           uint64   `json:"files"`
	MTime           string   `json:"mtime"`
	Ignored         bool     `json:"ignored"`
	IgnoreRule      string   `json:"ignore_rule,omitempty"`
	IgnoreReason    string   `json:"ignore_reason,omitempty"`
	WakeReason      string   `json:"wake_reason,omitempty"`
}

// LoadBuiltin loads all embedded YAML rule files plus optional user custom YAML rules.
func LoadAll(userRulesDir string) ([]Rule, error) {
	var all []Rule
	entries, err := builtinFS.ReadDir("builtin")
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		raw, err := builtinFS.ReadFile("builtin/" + e.Name())
		if err != nil {
			return nil, err
		}
		var rf ruleFile
		if err := yaml.Unmarshal(raw, &rf); err != nil {
			return nil, fmt.Errorf("parse builtin %s: %w", e.Name(), err)
		}
		all = append(all, rf.Rules...)
	}

	if userRulesDir != "" {
		if uEntries, err := os.ReadDir(userRulesDir); err == nil {
			for _, e := range uEntries {
				if !strings.HasSuffix(e.Name(), ".yaml") && !strings.HasSuffix(e.Name(), ".yml") {
					continue
				}
				raw, err := os.ReadFile(filepath.Join(userRulesDir, e.Name()))
				if err != nil {
					continue
				}
				var rf ruleFile
				if err := yaml.Unmarshal(raw, &rf); err != nil {
					return nil, fmt.Errorf("parse user rule %s: %w", e.Name(), err)
				}
				all = append(all, rf.Rules...)
			}
		}
	}
	return all, nil
}

// Evaluate applies built-in rules, rebuildable project artifact detection, and
// uninstalled app leftover detection against a snapshot + previous diff + ignore config.
func Evaluate(snap *snapshot.Snapshot, deltas map[string]int64, cfg *config.Config, ruleList []Rule) ([]ReviewItem, map[string]bool) {
	home := snap.System.HomeDir
	dirMap := make(map[string]scanner.DirEntry, len(snap.Scan.Dirs))
	for _, d := range snap.Scan.Dirs {
		dirMap[d.Path] = d
	}
	fileMap := make(map[string]scanner.FileEntry, len(snap.Scan.LargeFiles))
	for _, f := range snap.Scan.LargeFiles {
		fileMap[f.Path] = f
	}
	runningSet := make(map[string]bool, len(snap.System.RunningApps))
	for _, ra := range snap.System.RunningApps {
		runningSet[ra] = true
	}

	coveredPaths := make(map[string]bool)
	var items []ReviewItem

	// 1. Built-in & user YAML rules
	for _, r := range ruleList {
		resolved := resolveRulePaths(home, r.Paths, r.Preserve, dirMap, fileMap)
		if len(resolved) == 0 {
			continue
		}
		var totalPhys, totalFiles uint64
		var totalDelta int64
		var maxMTime int64
		for _, p := range resolved {
			if d, ok := dirMap[p]; ok {
				totalPhys += d.Phys
				totalFiles += d.Files
				if d.MTime > maxMTime {
					maxMTime = d.MTime
				}
			} else if f, ok := fileMap[p]; ok {
				totalPhys += f.Phys
				totalFiles++
				if f.MTime > maxMTime {
					maxMTime = f.MTime
				}
			}
			totalDelta += deltas[p]
		}
		minB := r.MinBytes
		if minB == 0 {
			minB = 50 * 1024 * 1024
		}
		if totalPhys < minB {
			continue
		}

		for _, p := range resolved {
			coveredPaths[p] = true
		}

		dispPath := contractHome(home, resolved[0])
		if len(resolved) > 1 {
			dispPath = fmt.Sprintf("%s (+%d 项)", contractHome(home, resolved[0]), len(resolved)-1)
		}
		if r.ActionMode == "cli_direct" && r.Command != "" {
			dispPath = "[CLI命令] " + r.Command
		}

		var warns []string
		for _, proc := range r.ProcessCheck {
			if runningSet[proc] {
				warns = append(warns, proc)
			}
		}

		contractedPaths := make([]string, len(resolved))
		for i, p := range resolved {
			contractedPaths[i] = contractHome(home, p)
		}

		it := ReviewItem{
			ID:              r.ID,
			RuleID:          r.ID,
			Source:          "builtin",
			Title:           r.Title,
			Category:        r.Category,
			Risk:            r.Risk,
			ReDownloadCost:  r.ReDownloadCost,
			ActionMode:      r.ActionMode,
			DefaultAction:   r.DefaultAction,
			DisplayPath:     dispPath,
			Paths:           contractedPaths,
			Command:         r.Command,
			Explain:         r.Explain,
			RunningWarnings: warns,
			PhysBytes:       totalPhys,
			DeltaBytes:      totalDelta,
			Files:           totalFiles,
			MTime:           fmtDate(maxMTime),
		}
		ApplyIgnore(cfg, home, &it)
		items = append(items, it)
	}

	// 2. Rebuildable project build/dependency artifacts under ProjectRoots
	artItems := detectProjectArtifacts(home, cfg, dirMap, deltas, coveredPaths)
	items = append(items, artItems...)

	// 3. Suspected uninstalled app leftovers in ~/Library/Application Support & Containers
	orphanItems := detectOrphanApps(home, cfg, snap, dirMap, deltas, coveredPaths)
	items = append(items, orphanItems...)

	sort.Slice(items, func(i, j int) bool { return items[i].PhysBytes > items[j].PhysBytes })
	return items, coveredPaths
}

func resolveRulePaths(home string, patterns, preserve []string, dirMap map[string]scanner.DirEntry, fileMap map[string]scanner.FileEntry) []string {
	presSet := make(map[string]bool, len(preserve))
	for _, pr := range preserve {
		presSet[pr] = true
	}
	seen := make(map[string]bool)
	var out []string

	addCandidate := func(p string) {
		p = filepath.Clean(p)
		if len(preserve) > 0 {
			// Expand immediate children in dirMap and fileMap, skipping preserved names
			prefix := p + "/"
			for dp := range dirMap {
				if !strings.HasPrefix(dp, prefix) {
					continue
				}
				rest := dp[len(prefix):]
				if strings.Contains(rest, "/") || presSet[rest] {
					continue
				}
				if !seen[dp] {
					seen[dp] = true
					out = append(out, dp)
				}
			}
			for fp := range fileMap {
				if !strings.HasPrefix(fp, prefix) {
					continue
				}
				rest := fp[len(prefix):]
				if strings.Contains(rest, "/") || presSet[rest] {
					continue
				}
				if !seen[fp] {
					seen[fp] = true
					out = append(out, fp)
				}
			}
			return
		}
		if _, ok := dirMap[p]; ok {
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
			return
		}
		if _, ok := fileMap[p]; ok && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}

	for _, raw := range patterns {
		exp := filepath.Clean(expandHome(home, raw))
		if strings.ContainsAny(exp, "*?[") {
			matchedSet := make(map[string]bool)
			var matches []string
			for dp := range dirMap {
				if ok, err := filepath.Match(exp, dp); err == nil && ok && !matchedSet[dp] {
					matchedSet[dp] = true
					matches = append(matches, dp)
				}
			}
			for fp := range fileMap {
				if ok, err := filepath.Match(exp, fp); err == nil && ok && !matchedSet[fp] {
					matchedSet[fp] = true
					matches = append(matches, fp)
				}
			}
			sort.Strings(matches)
			for _, m := range matches {
				addCandidate(m)
			}
		} else {
			addCandidate(exp)
		}
	}
	sort.Strings(out)
	return out
}

func detectProjectArtifacts(home string, cfg *config.Config, dirMap map[string]scanner.DirEntry, deltas map[string]int64, covered map[string]bool) []ReviewItem {
	artNames := map[string]string{
		"node_modules": "npm / pnpm install 可重装",
		"build":        "项目编译输出，下次构建自动生成（零重下成本）",
		".build":       "SwiftPM 编译产物，下次 swift build 自动重建（零重下成本）",
		"target":       "Rust/Java 编译产物，下次构建自动生成（零重下成本）",
		"Pods":         "CocoaPods 依赖，pod install 可恢复",
		".venv":        "Python 虚拟环境，uv sync / pip 可重建",
		"venv":         "Python 虚拟环境，可重建",
		"vendor":       "PHP/Go 依赖目录，composer / go mod 可恢复",
		".dart_tool":   "Flutter 增量编译缓存，flutter pub get 可重建",
		".next":        "Next.js 编译缓存，零重下成本",
		"dist":         "前端构建输出目录，零重下成本",
	}
	roots := cfg.ProjectRoots
	if len(roots) == 0 {
		roots = []string{"~/dev", "~/Projects", "~/Code", "~/workspace"}
	}
	var expRoots []string
	for _, r := range roots {
		expRoots = append(expRoots, filepath.Clean(expandHome(home, r)))
	}

	var candidates []scanner.DirEntry
	candSet := make(map[string]bool)
	for p, d := range dirMap {
		if d.Phys < 150*1024*1024 || covered[p] {
			continue
		}
		inRoot := false
		for _, er := range expRoots {
			if strings.HasPrefix(p, er+"/") {
				inRoot = true
				break
			}
		}
		if !inRoot {
			continue
		}
		if _, ok := artNames[filepath.Base(p)]; ok {
			candidates = append(candidates, d)
			candSet[p] = true
		}
	}

	// Exclude nested artifacts inside another artifact
	var top []scanner.DirEntry
	for _, d := range candidates {
		parts := strings.Split(d.Path, "/")
		nested := false
		for i := 1; i < len(parts); i++ {
			if candSet[strings.Join(parts[:i], "/")] {
				nested = true
				break
			}
		}
		if !nested {
			top = append(top, d)
		}
	}
	sort.Slice(top, func(i, j int) bool { return top[i].Phys > top[j].Phys })
	if len(top) > 40 {
		top = top[:40]
	}

	nowSec := time.Now().Unix()
	var items []ReviewItem
	for _, d := range top {
		covered[d.Path] = true
		cleanPath := filepath.Clean(d.Path)
		bn := filepath.Base(cleanPath)
		proj := filepath.Base(filepath.Dir(cleanPath))
		rel := filepath.ToSlash(contractHome(home, cleanPath))
		sum := sha256.Sum256([]byte(rel))
		cost := "low"
		if bn == "build" || bn == ".build" || bn == "target" || bn == ".next" || bn == "dist" || bn == ".dart_tool" {
			cost = "zero"
		}
		defAct := "keep"
		if cost == "zero" || (nowSec-d.MTime) > 30*86400 {
			defAct = "trash"
		}
		it := ReviewItem{
			ID:             fmt.Sprintf("artifact-%x-%s", sum[:4], sanitizeID(proj+"-"+bn)),
			RuleID:         "project-artifact",
			Source:         "artifact",
			Title:          fmt.Sprintf("%s/%s", proj, bn),
			Category:       "开发项目构建产物",
			Risk:           "safe",
			ReDownloadCost: cost,
			ActionMode:     "trash",
			DefaultAction:  defAct,
			DisplayPath:    rel,
			Paths:          []string{rel},
			Explain:        fmt.Sprintf("位于 %s 的可重建目录（%d 个文件，最后修改 %s）。%s。", rel, d.Files, fmtDate(d.MTime), artNames[bn]),
			PhysBytes:      d.Phys,
			DeltaBytes:     deltas[d.Path],
			Files:          d.Files,
			MTime:          fmtDate(d.MTime),
		}
		ApplyIgnore(cfg, home, &it)
		items = append(items, it)
	}
	return items
}

func detectOrphanApps(home string, cfg *config.Config, snap *snapshot.Snapshot, dirMap map[string]scanner.DirEntry, deltas map[string]int64, covered map[string]bool) []ReviewItem {
	// Targeted scans collect lightweight system context without indexing installed apps;
	// skip orphan heuristics when InstalledApps is empty on a targeted snapshot to avoid false positives.
	if snap.EffectiveScope() == snapshot.ScopeTargeted && len(snap.System.InstalledApps) == 0 {
		return nil
	}
	instNames := make(map[string]bool)
	instCompactNames := make(map[string]bool)
	instBids := make(map[string]bool)
	instBidSegs := make(map[string]bool)

	for _, a := range snap.System.InstalledApps {
		if nl := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(a.Name), ".app")); nl != "" {
			instNames[nl] = true
			if cn := compactAppToken(nl); cn != "" {
				instCompactNames[cn] = true
			}
		}
		if dl := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(a.DisplayName), ".app")); dl != "" {
			instNames[dl] = true
			if cd := compactAppToken(dl); cd != "" {
				instCompactNames[cd] = true
			}
		}
		if bl := strings.ToLower(strings.TrimSpace(a.BundleID)); bl != "" {
			instBids[bl] = true
			parts := strings.Split(bl, ".")
			for i := 1; i < len(parts); i++ {
				seg := compactAppToken(parts[i])
				if len(seg) >= 4 && !isGenericBundleSegment(seg) {
					instBidSegs[seg] = true
				}
			}
		}
	}

	isInstalled := func(folderName, localized string) bool {
		fl := strings.ToLower(strings.TrimSpace(folderName))
		ll := strings.ToLower(strings.TrimSpace(localized))
		if fl == "" {
			return false
		}
		if isSystemLibraryEntry(fl) {
			return true
		}
		cfl := compactAppToken(fl)
		cll := compactAppToken(ll)
		if instBids[fl] || instNames[fl] || (cfl != "" && instCompactNames[cfl]) ||
			(ll != "" && (instNames[ll] || (cll != "" && instCompactNames[cll]))) {
			return true
		}
		for bid := range instBids {
			if (len(bid) >= 5 && strings.Contains(fl, bid)) || (len(fl) >= 5 && strings.Contains(bid, fl)) {
				return true
			}
		}
		for nm := range instNames {
			if (len(nm) >= 4 && strings.Contains(fl, nm)) || (len(fl) >= 4 && strings.Contains(nm, fl)) {
				return true
			}
		}
		if len(cfl) >= 4 {
			for cnm := range instCompactNames {
				if len(cnm) >= 4 && (strings.Contains(cfl, cnm) || strings.Contains(cnm, cfl)) {
					return true
				}
			}
			for seg := range instBidSegs {
				if cfl == seg || strings.Contains(cfl, seg) || strings.Contains(seg, cfl) {
					return true
				}
			}
		}
		return false
	}

	appSupportBase := filepath.Join(home, "Library/Application Support")
	appSupportPrefix := appSupportBase + "/"
	appSupportChildren := make(map[string][]string)
	for dp := range dirMap {
		if !strings.HasPrefix(dp, appSupportPrefix) {
			continue
		}
		parent := filepath.Dir(dp)
		if filepath.Dir(parent) == appSupportBase {
			appSupportChildren[parent] = append(appSupportChildren[parent], filepath.Base(dp))
		}
	}

	hasInstalledChild := func(dirPath string) bool {
		seen := make(map[string]bool)
		for _, child := range appSupportChildren[dirPath] {
			seen[child] = true
			if isInstalled(child, "") {
				return true
			}
		}
		if entries, err := os.ReadDir(dirPath); err == nil {
			for _, e := range entries {
				if !e.IsDir() || seen[e.Name()] {
					continue
				}
				if isInstalled(e.Name(), "") {
					return true
				}
			}
		}
		return false
	}

	bases := []string{
		appSupportBase,
		filepath.Join(home, "Library/Containers"),
	}

	var items []ReviewItem
	for _, base := range bases {
		prefix := base + "/"
		for p, d := range dirMap {
			if !strings.HasPrefix(p, prefix) || d.Phys < 150*1024*1024 || covered[p] {
				continue
			}
			rel := p[len(prefix):]
			if strings.Contains(rel, "/") {
				continue
			}
			loc := snap.System.ContainerNames[rel]
			if isInstalled(rel, loc) {
				continue
			}
			if base == appSupportBase && hasInstalledChild(p) {
				continue
			}
			covered[p] = true
			title := fmt.Sprintf("疑似卸载残留: %s", rel)
			if loc != "" {
				title = fmt.Sprintf("疑似卸载残留: %s（Finder显示：%s）", rel, loc)
			}
			cPath := contractHome(home, p)
			sum := sha256.Sum256([]byte(cPath))
			it := ReviewItem{
				ID:             fmt.Sprintf("orphan-%x-%s", sum[:4], sanitizeID(filepath.Base(base)+"-"+rel)),
				RuleID:         "suspected-orphan",
				Source:         "orphan",
				Title:          title,
				Category:       "疑似卸载软件残留",
				Risk:           "review",
				ReDownloadCost: "high",
				ActionMode:     "backup_recommended",
				DefaultAction:  "keep",
				DisplayPath:    cPath,
				Paths:          []string{cPath},
				LocalizedName:  loc,
				Explain:        fmt.Sprintf("在 /Applications 中未匹配到对应主程序（最后修改 %s，%d 个文件）。注意：可能是厂商目录或应用用户数据/登录态，清理前务必核实，建议先由 Agent 核实或冷备到外置盘再清理。", fmtDate(d.MTime), d.Files),
				PhysBytes:      d.Phys,
				DeltaBytes:     deltas[p],
				Files:          d.Files,
				MTime:          fmtDate(d.MTime),
			}
			ApplyIgnore(cfg, home, &it)
			items = append(items, it)
		}
	}
	return items
}

func isSystemLibraryEntry(lowerName string) bool {
	return strings.HasPrefix(lowerName, "com.apple.") ||
		strings.HasPrefix(lowerName, "group.com.apple.") ||
		lowerName == "apple" ||
		lowerName == "cloudkit" ||
		lowerName == "crashreporter" ||
		lowerName == "mobilesync"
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

// ApplyIgnore evaluates review ignore and bloat watchdog status on a ReviewItem.
func ApplyIgnore(cfg *config.Config, home string, it *ReviewItem) {
	if cfg == nil {
		it.Ignored = false
		it.IgnoreRule = ""
		it.IgnoreReason = ""
		it.WakeReason = ""
		return
	}
	cands := it.Paths
	if len(cands) == 0 && it.DisplayPath != "" {
		cands = []string{it.DisplayPath}
	}
	var matchedRule *config.IgnoreRule
	var matchedWake string
	for _, p := range cands {
		if r, wake := cfg.MatchIgnore(home, p, it.RuleID, it.PhysBytes, it.DeltaBytes); r != nil {
			if matchedRule == nil || (matchedWake == "" && wake != "") {
				matchedRule = r
				matchedWake = wake
			}
			if wake != "" {
				break
			}
		}
	}
	if matchedRule != nil {
		it.Ignored = true
		it.IgnoreRule = matchedRule.Match
		it.IgnoreReason = matchedRule.Reason
		it.WakeReason = matchedWake
	} else {
		it.Ignored = false
		it.IgnoreRule = ""
		it.IgnoreReason = ""
		it.WakeReason = ""
	}
}

func expandHome(home, p string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

func contractHome(home, p string) string {
	if p == home {
		return "~"
	}
	if strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}

func fmtDate(ts int64) string {
	if ts <= 0 {
		return "—"
	}
	return time.Unix(ts, 0).Format("2006-01-02")
}

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if len(out) > 48 {
		out = out[:48]
	}
	return out
}
