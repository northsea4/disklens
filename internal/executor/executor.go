package executor

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/northsea4/disklens/internal/macos"
	"github.com/northsea4/disklens/internal/plan"
)

const (
	DefaultBackupReserveBytes uint64 = 2 << 30 // 2 GiB safety margin
	maxCmdOutputBytes                = 64 * 1024
)

// WhitelistedCommandSteps maps allowed Direct CLI Purge strings to safe, shell-free argv sequences.
var whitelistedCommands = map[string][][]string{
	"docker builder prune -af && docker container prune -f": {
		{"docker", "builder", "prune", "-af"},
		{"docker", "container", "prune", "-f"},
	},
	"xcrun simctl delete unavailable": {
		{"xcrun", "simctl", "delete", "unavailable"},
	},
	"go clean -modcache": {
		{"go", "clean", "-modcache"},
	},
	"pnpm store prune": {
		{"pnpm", "store", "prune"},
	},
	"uv cache clean": {
		{"uv", "cache", "clean"},
	},
	"brew cleanup -s": {
		{"brew", "cleanup", "-s"},
	},
}

// Options configures a dry-run or execution pass over a Cleanup Plan.
type Options struct {
	HomeDir                string
	DataDir                string
	PlanPath               string // Optional; defaults to plan.PlanPath(DataDir)
	BackupRoot             string // Optional override over plan.BackupRoot / config.BackupRoot
	Apply                  bool   // false = dry-run (default)
	Gzip                   bool   // use .tar.gz instead of .tar for cold backups
	BackupReserveBytes     uint64 // defaults to 2 GiB when 0
	Out                    io.Writer
	TrashFn                func(absPath string) error
	DiskUsageFn            func(path string) (macos.DiskUsage, error)
	RunningAppsFn          func() []string
	CommandRunnerFn        func(ctx context.Context, argv []string) (string, error)
	SkipBackupSpaceReserve bool // only for tests needing tiny temp filesystems without mocking DiskUsageFn
}

type ValidationIssue struct {
	ItemID  string `json:"item_id"`
	Level   string `json:"level"` // error | warning
	Message string `json:"message"`
}

type Report struct {
	DryRun         bool                `json:"dry_run"`
	BackupSession  string              `json:"backup_session,omitempty"`
	Issues         []ValidationIssue   `json:"issues"`
	HistoryEntries []plan.HistoryEntry `json:"history_entries"`
	CompletedIDs   map[string]bool     `json:"-"`
	HasErrors      bool                `json:"has_errors"`
}

type ManifestItem struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	SourcePaths []string `json:"source_paths"`
	ParentDir   string   `json:"parent_dir"`
	ArchivePath string   `json:"archive_path"`
	SHA256      string   `json:"sha256"`
	Gzip        bool     `json:"gzip"`
	Trashed     bool     `json:"trashed"`
	CreatedAt   string   `json:"created_at"`
}

type Manifest struct {
	Version    int            `json:"version"`
	CreatedAt  string         `json:"created_at"`
	BackupRoot string         `json:"backup_root"`
	Items      []ManifestItem `json:"items"`
}

// IsCommandAllowed checks whether cmd matches the hardcoded Direct CLI Purge whitelist.
func IsCommandAllowed(cmd string) bool {
	_, ok := whitelistedCommands[strings.TrimSpace(cmd)]
	return ok
}

// CheckRedline verifies that rawPath does not target or traverse into any hardcoded Redline path.
func CheckRedline(home, rawPath string) error {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return fmt.Errorf("redline: empty path rejected")
	}
	abs := expandHome(home, trimmed)
	if !filepath.IsAbs(abs) {
		return fmt.Errorf("redline: non-absolute path %q rejected", rawPath)
	}
	abs = filepath.Clean(abs)

	// Check logical cleaned path first
	if err := matchRedlinePath(home, abs); err != nil {
		return err
	}

	// Resolve symlinks on ancestor directories (without dereferencing a leaf symlink itself,
	// since NSFileManager trashItemAtURL trashes symlinks without following them).
	// Also resolve multi-hop symlink chains (including dangling links) on the leaf target.
	if resolvedLeafDir, err := resolvePathResolvingLinks(filepath.Dir(abs), 0); err == nil {
		resolved := filepath.Clean(filepath.Join(resolvedLeafDir, filepath.Base(abs)))
		if err := matchRedlinePath(home, resolved); err != nil {
			return fmt.Errorf("%w (via symlink ancestor %s)", err, resolved)
		}
	}
	if fi, err := os.Lstat(abs); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		if target, err := resolvePathResolvingLinks(abs, 0); err == nil {
			if err := matchRedlinePath(home, filepath.Clean(target)); err != nil {
				return fmt.Errorf("%w (symlink target %s)", err, target)
			}
		}
	}
	return nil
}

func resolvePathResolvingLinks(p string, depth int) (string, error) {
	p = filepath.Clean(p)
	if depth > 16 {
		return "", fmt.Errorf("too many levels of symbolic links: %s", p)
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(resolved), nil
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p, nil
	}
	resolvedParent, err := resolvePathResolvingLinks(parent, depth+1)
	if err != nil {
		return "", err
	}
	cur := filepath.Join(resolvedParent, filepath.Base(p))
	if fi, err := os.Lstat(cur); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		rawTarget, rerr := os.Readlink(cur)
		if rerr != nil {
			return cur, nil
		}
		targetAbs := rawTarget
		if !filepath.IsAbs(targetAbs) {
			targetAbs = filepath.Join(resolvedParent, targetAbs)
		}
		return resolvePathResolvingLinks(targetAbs, depth+1)
	}
	return cur, nil
}

// CheckBackupRoot validates that rawRoot is an absolute, non-redline directory
// and does not overlap with any cleanup source path in plan p.
func CheckBackupRoot(home, rawRoot string, p *plan.Plan) (string, error) {
	trimmed := strings.TrimSpace(rawRoot)
	if trimmed == "" {
		return "", fmt.Errorf("backup_root must not be empty")
	}
	absRoot := expandHome(home, trimmed)
	if !filepath.IsAbs(absRoot) {
		return "", fmt.Errorf("backup_root %q must be an absolute path", rawRoot)
	}
	absRoot = filepath.Clean(absRoot)
	if err := CheckRedline(home, absRoot); err != nil {
		return "", fmt.Errorf("backup_root violates %w", err)
	}
	resolvedRoot := absRoot
	if r, err := resolvePathResolvingLinks(absRoot, 0); err == nil {
		resolvedRoot = r
	}
	if p != nil {
		for _, it := range p.Items {
			if it.Action != plan.ActionTrash && it.Action != plan.ActionBackupThenTrash {
				continue
			}
			for _, rawP := range plan.ConcretePaths(it) {
				srcAbs := filepath.Clean(expandHome(home, rawP))
				if !filepath.IsAbs(srcAbs) {
					continue
				}
				resolvedSrc := srcAbs
				if r, err := resolvePathResolvingLinks(srcAbs, 0); err == nil {
					resolvedSrc = r
				}
				if hasPathPrefixFold(resolvedRoot, resolvedSrc) || hasPathPrefixFold(resolvedSrc, resolvedRoot) ||
					hasPathPrefixFold(absRoot, srcAbs) || hasPathPrefixFold(srcAbs, absRoot) {
					return "", fmt.Errorf("backup_root %q overlaps with cleanup source path %q (%s)", absRoot, rawP, it.ID)
				}
			}
		}
	}
	return absRoot, nil
}

func matchRedlinePath(home, cleanAbs string) error {
	cleanHome := filepath.Clean(home)
	if cleanHome == "" || cleanHome == "/" {
		return fmt.Errorf("redline: invalid home directory %q", home)
	}
	homeVariants := []string{cleanHome}
	if rh, err := filepath.EvalSymlinks(cleanHome); err == nil {
		rh = filepath.Clean(rh)
		if rh != cleanHome {
			homeVariants = append(homeVariants, rh)
		}
	}

	// 1. Subtree-protected redlines: exact path OR anything underneath is strictly forbidden.
	subtreeRedlines := []string{
		"/System",
		"/bin",
		"/sbin",
		"/usr",
		"/etc",
		"/private/etc",
		"/Library/Keychains",
	}
	for _, h := range homeVariants {
		subtreeRedlines = append(subtreeRedlines,
			filepath.Join(h, ".ssh"),
			filepath.Join(h, ".gnupg"),
			filepath.Join(h, "Library/Keychains"),
			filepath.Join(h, "Library/Application Support/MobileSync"),
			filepath.Join(h, "Library/Containers/com.tencent.qq"),
			filepath.Join(h, "Library/Containers/com.tencent.xinWeChat"),
			filepath.Join(h, "Library/Group Containers/HUAQ24HBR6.dev.orbstack"),
		)
	}
	for _, rl := range subtreeRedlines {
		rl = filepath.Clean(rl)
		if hasPathPrefixFold(cleanAbs, rl) {
			return fmt.Errorf("redline protected subtree: %s", rl)
		}
	}

	// 2. Exact-protected roots & redline container ancestors (exact match forbidden; safe leaf children allowed).
	exactRedlines := []string{
		"/",
		"/Applications",
		"/Library",
		"/Users",
		"/opt",
		"/opt/homebrew",
	}
	for _, h := range homeVariants {
		exactRedlines = append(exactRedlines,
			h,
			filepath.Join(h, "Library"),
			filepath.Join(h, "Library/Application Support"),
			filepath.Join(h, "Library/Caches"),
			filepath.Join(h, "Library/Containers"),
			filepath.Join(h, "Library/Group Containers"),
			filepath.Join(h, "Library/Application Support/Google/Chrome"),
			filepath.Join(h, "Desktop"),
			filepath.Join(h, "Documents"),
			filepath.Join(h, "Downloads"),
			filepath.Join(h, "Pictures"),
			filepath.Join(h, "dev"),
		)
	}
	for _, rl := range exactRedlines {
		if equalPathFold(cleanAbs, rl) {
			return fmt.Errorf("redline protected root: %s", rl)
		}
	}
	return nil
}

func equalPathFold(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func hasPathPrefixFold(path, prefix string) bool {
	p := filepath.Clean(path)
	pref := filepath.Clean(prefix)
	if equalPathFold(p, pref) {
		return true
	}
	if pref == "/" {
		return strings.HasPrefix(p, "/")
	}
	pSegs := strings.Split(p, "/")
	prefSegs := strings.Split(pref, "/")
	if len(pSegs) < len(prefSegs) {
		return false
	}
	for i, seg := range prefSegs {
		if !strings.EqualFold(pSegs[i], seg) {
			return false
		}
	}
	return true
}

// Validate checks the Cleanup Plan against redlines, path existence, running apps,
// cold-backup volume capacity, and command whitelist without mutating anything.
func Validate(p *plan.Plan, opts Options) (*Report, error) {
	opts = normalizeOptions(opts)
	rep := &Report{
		DryRun:       !opts.Apply,
		CompletedIDs: make(map[string]bool),
	}
	if err := plan.ValidatePlan(p); err != nil {
		return nil, err
	}
	if opts.DataDir != "" {
		if _, err := plan.LoadHistory(opts.DataDir); err != nil {
			return nil, fmt.Errorf("history.json corrupted (refusing to run until fixed): %w", err)
		}
		if _, exists, err := plan.LoadPlan(opts.DataDir); exists && err != nil && (opts.PlanPath == "" || opts.PlanPath == plan.PlanPath(opts.DataDir)) {
			return nil, fmt.Errorf("plan.json corrupted: %w", err)
		}
	}

	running := opts.RunningAppsFn()
	runningSet := make(map[string]bool, len(running))
	for _, r := range running {
		runningSet[strings.ToLower(r)] = true
	}

	var totalBackupBytes uint64
	var hasBackupItems bool

	for _, it := range p.Items {
		if it.Action == plan.ActionKeep {
			continue
		}
		if it.Action == plan.ActionCommand {
			if !IsCommandAllowed(it.Command) {
				rep.HasErrors = true
				rep.Issues = append(rep.Issues, ValidationIssue{
					ItemID:  it.ID,
					Level:   "error",
					Message: fmt.Sprintf("command %q is NOT in the hardcoded whitelist", it.Command),
				})
			} else {
				rep.Issues = append(rep.Issues, ValidationIssue{
					ItemID:  it.ID,
					Level:   "warning",
					Message: fmt.Sprintf("[不进废纸篓] Direct CLI Purge: %s", it.Command),
				})
			}
			continue
		}

		// Trash or BackupThenTrash
		paths := plan.ConcretePaths(it)
		for _, rawP := range paths {
			if err := CheckRedline(opts.HomeDir, rawP); err != nil {
				rep.HasErrors = true
				rep.Issues = append(rep.Issues, ValidationIssue{
					ItemID:  it.ID,
					Level:   "error",
					Message: err.Error(),
				})
				continue
			}
			abs := expandHome(opts.HomeDir, rawP)
			if _, err := os.Lstat(abs); err != nil {
				rep.Issues = append(rep.Issues, ValidationIssue{
					ItemID:  it.ID,
					Level:   "warning",
					Message: fmt.Sprintf("path not found on disk (will skip if missing): %s", rawP),
				})
			}
		}

		if it.Action == plan.ActionBackupThenTrash {
			hasBackupItems = true
			if it.PhysBytes > math.MaxUint64-totalBackupBytes {
				rep.HasErrors = true
				rep.Issues = append(rep.Issues, ValidationIssue{
					ItemID:  it.ID,
					Level:   "error",
					Message: "total cold backup size overflows uint64",
				})
			} else {
				totalBackupBytes += it.PhysBytes
			}
		}

		// Advisory running-app check based on title/path hints
		lowerTitle := strings.ToLower(it.Title + " " + it.DisplayPath)
		for appLower := range runningSet {
			if strings.Contains(lowerTitle, appLower) {
				rep.Issues = append(rep.Issues, ValidationIssue{
					ItemID:  it.ID,
					Level:   "warning",
					Message: fmt.Sprintf("active process detected (%s): close app before cleaning", appLower),
				})
			}
		}
	}

	if hasBackupItems {
		rawRoot := resolveBackupRoot(p, opts)
		if rawRoot == "" {
			rep.HasErrors = true
			rep.Issues = append(rep.Issues, ValidationIssue{
				Level:   "error",
				Message: "cold backup items selected, but no external backup_root is configured (pass --backup-root or select an external volume)",
			})
		} else if bRoot, berr := CheckBackupRoot(opts.HomeDir, rawRoot, p); berr != nil {
			rep.HasErrors = true
			rep.Issues = append(rep.Issues, ValidationIssue{
				Level:   "error",
				Message: berr.Error(),
			})
		} else {
			fi, err := os.Stat(bRoot)
			if err != nil || !fi.IsDir() {
				rep.HasErrors = true
				rep.Issues = append(rep.Issues, ValidationIssue{
					Level:   "error",
					Message: fmt.Sprintf("backup_root %q is not an accessible directory", bRoot),
				})
			} else if !opts.SkipBackupSpaceReserve {
				du, err := opts.DiskUsageFn(bRoot)
				if err != nil {
					rep.HasErrors = true
					rep.Issues = append(rep.Issues, ValidationIssue{
						Level:   "error",
						Message: fmt.Sprintf("statfs backup_root %q failed: %v", bRoot, err),
					})
				} else if du.FreeBytes < opts.BackupReserveBytes || totalBackupBytes > du.FreeBytes-opts.BackupReserveBytes {
					rep.HasErrors = true
					rep.Issues = append(rep.Issues, ValidationIssue{
						Level: "error",
						Message: fmt.Sprintf("insufficient free space on %s: need %d + %d reserve bytes, only %d bytes free",
							bRoot, totalBackupBytes, opts.BackupReserveBytes, du.FreeBytes),
					})
				} else if isFATOrExFAT(du.FSType) {
					verifyCmd := "tar -tf"
					if opts.Gzip {
						verifyCmd = "tar -tzf"
					}
					rep.Issues = append(rep.Issues, ValidationIssue{
						Level:   "warning",
						Message: fmt.Sprintf("backup_root %s uses %s: forcing BSD tar archive + %s + SHA-256 + restore.sh", bRoot, du.FSType, verifyCmd),
					})
				}
			}
		}
	}

	return rep, nil
}

// Run executes Validate (if DryRun) or full transactional cleanup (when opts.Apply is true).
// When Apply is true, completed entries are recorded in history.json and removed from plan.json.
func Run(ctx context.Context, p *plan.Plan, opts Options) (*Report, error) {
	opts = normalizeOptions(opts)
	rep, err := Validate(p, opts)
	if err != nil {
		return nil, err
	}
	if !opts.Apply {
		return rep, nil
	}
	if rep.HasErrors {
		return rep, fmt.Errorf("plan validation failed; resolve errors before applying")
	}

	var sessionDir string
	var manifest Manifest
	usedArchives := make(map[string]bool)
	ensureSession := func() (string, error) {
		if sessionDir != "" {
			return sessionDir, nil
		}
		bRoot := resolveBackupRoot(p, opts)
		baseName := "disklens-backup-" + time.Now().Format("20060102-150405")
		var dir string
		var mkdirErr error
		for suffix := 1; suffix <= 1000; suffix++ {
			cand := baseName
			if suffix > 1 {
				cand = fmt.Sprintf("%s-%d", baseName, suffix)
			}
			full := filepath.Join(bRoot, cand)
			mkdirErr = os.Mkdir(full, 0o755)
			if mkdirErr == nil {
				dir = full
				break
			}
			if !errors.Is(mkdirErr, os.ErrExist) {
				break
			}
		}
		if dir == "" {
			return "", fmt.Errorf("create backup session dir under %s: %w", bRoot, mkdirErr)
		}
		sessionDir = dir
		rep.BackupSession = sessionDir
		manifest = Manifest{
			Version:    1,
			CreatedAt:  time.Now().Format(time.RFC3339),
			BackupRoot: bRoot,
		}
		return sessionDir, nil
	}

	origItems := append([]plan.PlanEntry(nil), p.Items...)
	persistItem := func(entry plan.HistoryEntry) error {
		if opts.DataDir == "" {
			return nil
		}
		if err := plan.AppendHistory(opts.DataDir, []plan.HistoryEntry{entry}); err != nil {
			return fmt.Errorf("append history.json: %w", err)
		}
		if !rep.CompletedIDs[entry.ID] {
			return nil
		}
		remaining := make([]plan.PlanEntry, 0, len(origItems))
		for _, orig := range origItems {
			if rep.CompletedIDs[orig.ID] {
				continue
			}
			remaining = append(remaining, orig)
		}
		p.Items = remaining
		if err := savePlanAtPath(opts, p); err != nil {
			return fmt.Errorf("update plan.json: %w", err)
		}
		return nil
	}

	for _, it := range origItems {
		if it.Action == plan.ActionKeep {
			continue
		}
		if err := ctx.Err(); err != nil {
			rep.HasErrors = true
			rep.Issues = append(rep.Issues, ValidationIssue{
				ItemID:  it.ID,
				Level:   "error",
				Message: fmt.Sprintf("execution cancelled before item %s: %v", it.ID, err),
			})
			break
		}
		nowStr := time.Now().Format(time.RFC3339)
		switch it.Action {
		case plan.ActionBackupThenTrash:
			entry, skipped, err := executeBackupThenTrash(ctx, it, opts, ensureSession, &manifest, usedArchives)
			if skipped {
				rep.Issues = append(rep.Issues, ValidationIssue{
					ItemID:  it.ID,
					Level:   "warning",
					Message: fmt.Sprintf("skipped cold backup for missing path(s): %s", it.DisplayPath),
				})
				continue
			}
			entry.ExecutedAt = nowStr
			rep.HistoryEntries = append(rep.HistoryEntries, entry)
			if err != nil {
				rep.HasErrors = true
				rep.Issues = append(rep.Issues, ValidationIssue{ItemID: it.ID, Level: "error", Message: err.Error()})
			} else {
				rep.CompletedIDs[it.ID] = true
			}
			if perr := persistItem(entry); perr != nil {
				return rep, perr
			}

		case plan.ActionTrash:
			entry := plan.HistoryEntry{
				ID:          it.ID,
				RuleID:      it.RuleID,
				Title:       it.Title,
				Action:      it.Action,
				DisplayPath: it.DisplayPath,
				Paths:       it.Paths,
				PhysBytes:   it.PhysBytes,
				ExecutedAt:  nowStr,
				Status:      plan.HistoryCompleted,
			}
			var errs []string
			trashedCount := 0
			for _, rawP := range plan.ConcretePaths(it) {
				if err := CheckRedline(opts.HomeDir, rawP); err != nil {
					errs = append(errs, err.Error())
					break
				}
				abs := expandHome(opts.HomeDir, rawP)
				if _, statErr := os.Lstat(abs); errors.Is(statErr, os.ErrNotExist) {
					continue
				} else if statErr != nil {
					errs = append(errs, statErr.Error())
					break
				}
				if err := opts.TrashFn(abs); err != nil {
					errs = append(errs, err.Error())
					break
				}
				trashedCount++
			}
			if len(errs) == 0 && trashedCount == 0 {
				rep.Issues = append(rep.Issues, ValidationIssue{
					ItemID:  it.ID,
					Level:   "warning",
					Message: fmt.Sprintf("skipped trash for missing path(s): %s", it.DisplayPath),
				})
				continue
			}
			if len(errs) > 0 {
				entry.Status = plan.HistoryFailed
				entry.Error = strings.Join(errs, "; ")
				rep.HasErrors = true
				rep.Issues = append(rep.Issues, ValidationIssue{ItemID: it.ID, Level: "error", Message: entry.Error})
			} else {
				rep.CompletedIDs[it.ID] = true
			}
			rep.HistoryEntries = append(rep.HistoryEntries, entry)
			if perr := persistItem(entry); perr != nil {
				return rep, perr
			}

		case plan.ActionCommand:
			entry := plan.HistoryEntry{
				ID:          it.ID,
				RuleID:      it.RuleID,
				Title:       it.Title,
				Action:      it.Action,
				DisplayPath: it.DisplayPath,
				PhysBytes:   it.PhysBytes,
				Command:     it.Command,
				ExecutedAt:  nowStr,
				Status:      plan.HistoryCompleted,
			}
			fmt.Fprintf(opts.Out, "\n[!] Direct CLI Purge (不经过系统废纸篓，无法从废纸篓放回):\n    $ %s\n", it.Command)
			steps, ok := whitelistedCommands[strings.TrimSpace(it.Command)]
			if !ok {
				entry.Status = plan.HistoryFailed
				entry.Error = fmt.Sprintf("command %q rejected by whitelist", it.Command)
				rep.HasErrors = true
				rep.Issues = append(rep.Issues, ValidationIssue{ItemID: it.ID, Level: "error", Message: entry.Error})
				rep.HistoryEntries = append(rep.HistoryEntries, entry)
				if perr := persistItem(entry); perr != nil {
					return rep, perr
				}
				continue
			}
			var cmdErr error
			for _, argv := range steps {
				if outStr, err := opts.CommandRunnerFn(ctx, argv); err != nil {
					cmdErr = fmt.Errorf("%s: %w (%s)", strings.Join(argv, " "), err, strings.TrimSpace(outStr))
					break
				}
			}
			if cmdErr != nil {
				entry.Status = plan.HistoryFailed
				entry.Error = cmdErr.Error()
				rep.HasErrors = true
				rep.Issues = append(rep.Issues, ValidationIssue{ItemID: it.ID, Level: "error", Message: entry.Error})
			} else {
				rep.CompletedIDs[it.ID] = true
			}
			rep.HistoryEntries = append(rep.HistoryEntries, entry)
			if perr := persistItem(entry); perr != nil {
				return rep, perr
			}
		}
	}

	return rep, nil
}

func executeBackupThenTrash(ctx context.Context, it plan.PlanEntry, opts Options, ensureSession func() (string, error), manifest *Manifest, usedArchives map[string]bool) (plan.HistoryEntry, bool, error) {
	entry := plan.HistoryEntry{
		ID:          it.ID,
		RuleID:      it.RuleID,
		Title:       it.Title,
		Action:      it.Action,
		DisplayPath: it.DisplayPath,
		Paths:       it.Paths,
		PhysBytes:   it.PhysBytes,
		Status:      plan.HistoryFailed,
	}

	rawPaths := plan.ConcretePaths(it)
	var absPaths []string
	seenAbs := make(map[string]bool)
	for _, rp := range rawPaths {
		if err := CheckRedline(opts.HomeDir, rp); err != nil {
			entry.Error = err.Error()
			return entry, false, err
		}
		abs := filepath.Clean(expandHome(opts.HomeDir, rp))
		if seenAbs[abs] {
			continue
		}
		if _, err := os.Lstat(abs); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			entry.Error = err.Error()
			return entry, false, err
		}
		seenAbs[abs] = true
		absPaths = append(absPaths, abs)
	}
	if len(absPaths) == 0 {
		return entry, true, nil
	}

	sessionDir, err := ensureSession()
	if err != nil {
		entry.Error = err.Error()
		return entry, false, err
	}

	// Determine archive layout: if all share the same parent dir, tar relative to that parent dir.
	// Otherwise tar relative to "/" with leading "/" stripped.
	parentDir := filepath.Dir(absPaths[0])
	sameParent := true
	for _, ap := range absPaths[1:] {
		if filepath.Dir(ap) != parentDir {
			sameParent = false
			break
		}
	}
	if !sameParent {
		parentDir = "/"
	}

	relNames := make([]string, len(absPaths))
	for i, ap := range absPaths {
		if sameParent {
			relNames[i] = filepath.Base(ap)
		} else {
			relNames[i] = strings.TrimPrefix(ap, "/")
		}
	}

	ext := ".tar"
	createFlag := "-cf"
	verifyFlag := "-tf"
	if opts.Gzip {
		ext = ".tar.gz"
		createFlag = "-czf"
		verifyFlag = "-tzf"
	}
	baseSlug := sanitizeSlug(it.ID)
	archiveName := baseSlug + ext
	if usedArchives[archiveName] {
		sum := sha256.Sum256([]byte(it.ID))
		archiveName = fmt.Sprintf("%s-%x%s", baseSlug, sum[:4], ext)
	}
	for idx := 2; usedArchives[archiveName]; idx++ {
		archiveName = fmt.Sprintf("%s-%d%s", baseSlug, idx, ext)
	}
	usedArchives[archiveName] = true
	archivePath := filepath.Join(sessionDir, archiveName)

	createArgs := append([]string{"tar", createFlag, archivePath, "-C", parentDir, "--"}, relNames...)
	if outStr, err := opts.CommandRunnerFn(ctx, createArgs); err != nil {
		_ = os.Remove(archivePath)
		entry.Error = fmt.Sprintf("tar create failed: %v (%s)", err, strings.TrimSpace(outStr))
		return entry, false, errors.New(entry.Error)
	}

	verifyArgs := []string{"tar", verifyFlag, archivePath}
	if outStr, err := opts.CommandRunnerFn(ctx, verifyArgs); err != nil {
		_ = os.Remove(archivePath)
		entry.Error = fmt.Sprintf("tar verify failed: %v (%s)", err, strings.TrimSpace(outStr))
		return entry, false, errors.New(entry.Error)
	}

	sumHex, err := fileSHA256(archivePath)
	if err != nil {
		_ = os.Remove(archivePath)
		entry.Error = fmt.Sprintf("sha256 %s: %v", archivePath, err)
		return entry, false, errors.New(entry.Error)
	}

	restorePath := filepath.Join(sessionDir, "restore.sh")
	mItem := ManifestItem{
		ID:          it.ID,
		Title:       it.Title,
		SourcePaths: absPaths,
		ParentDir:   parentDir,
		ArchivePath: archivePath,
		SHA256:      sumHex,
		Gzip:        opts.Gzip,
		Trashed:     false,
		CreatedAt:   time.Now().Format(time.RFC3339),
	}
	manifest.Items = append(manifest.Items, mItem)
	if err := writeManifestAndRestore(sessionDir, manifest); err != nil {
		entry.Error = fmt.Sprintf("write manifest/restore.sh: %v", err)
		return entry, false, errors.New(entry.Error)
	}

	// Only after archive + tar -tf + SHA-256 + manifest.json + restore.sh all succeed -> Trash sources!
	for _, ap := range absPaths {
		if err := opts.TrashFn(ap); err != nil {
			entry.Error = fmt.Sprintf("archive saved at %s, but trash %s failed: %v", archivePath, ap, err)
			return entry, false, errors.New(entry.Error)
		}
	}

	manifest.Items[len(manifest.Items)-1].Trashed = true
	if err := writeManifestAndRestore(sessionDir, manifest); err != nil {
		entry.Error = fmt.Sprintf("update manifest trashed state: %v", err)
		return entry, false, errors.New(entry.Error)
	}

	entry.Status = plan.HistoryCompleted
	entry.ArchivePath = archivePath
	entry.SHA256 = sumHex
	entry.RestorePath = restorePath
	return entry, false, nil
}

func writeManifestAndRestore(sessionDir string, m *Manifest) error {
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	mPath := filepath.Join(sessionDir, "manifest.json")
	if err := atomicWriteMode(mPath, raw, 0o644); err != nil {
		return err
	}

	var b strings.Builder
	b.WriteString("#!/usr/bin/env bash\n")
	b.WriteString("set -euo pipefail\n\n")
	b.WriteString("SCRIPT_DIR=\"$(cd \"$(dirname \"${BASH_SOURCE[0]}\")\" && pwd)\"\n\n")
	for _, it := range m.Items {
		arcBase := filepath.Base(it.ArchivePath)
		extractFlag := "-xf"
		if it.Gzip {
			extractFlag = "-xzf"
		}
		fmt.Fprintf(&b, "echo \"Verifying %s...\"\n", arcBase)
		fmt.Fprintf(&b, "echo \"%s  $SCRIPT_DIR/%s\" | shasum -a 256 -c -\n", it.SHA256, arcBase)
		fmt.Fprintf(&b, "mkdir -p %s\n", shellQuote(it.ParentDir))
		fmt.Fprintf(&b, "tar %s \"$SCRIPT_DIR/%s\" -C %s\n\n", extractFlag, arcBase, shellQuote(it.ParentDir))
	}
	b.WriteString("echo \"All archives verified and restored.\"\n")

	rPath := filepath.Join(sessionDir, "restore.sh")
	return atomicWriteMode(rPath, []byte(b.String()), 0o755)
}

func savePlanAtPath(opts Options, p *plan.Plan) error {
	if opts.PlanPath == "" || opts.PlanPath == plan.PlanPath(opts.DataDir) {
		return plan.SavePlan(opts.DataDir, p)
	}
	if err := plan.ValidatePlan(p); err != nil {
		return err
	}
	p.UpdatedAt = time.Now().Format(time.RFC3339)
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return atomicWriteMode(opts.PlanPath, raw, 0o644)
}

func atomicWriteMode(target string, data []byte, mode os.FileMode) error {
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
	if err := tmp.Chmod(mode); err != nil {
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

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// runBoundedCommand runs argv directly (no shell) in its own process group and caps output at 64 KiB.
func runBoundedCommand(ctx context.Context, argv []string) (string, error) {
	if len(argv) == 0 {
		return "", fmt.Errorf("empty command")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var buf limitedBuffer
	buf.limit = maxCmdOutputBytes
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	if err := cmd.Start(); err != nil {
		return "", err
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	select {
	case <-ctx.Done():
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		<-done
		return buf.String(), ctx.Err()
	case err := <-done:
		return buf.String(), err
	}
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	rem := l.limit - l.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			l.buf.Write(p[:rem])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}

func (l *limitedBuffer) String() string {
	return l.buf.String()
}

func normalizeOptions(opts Options) Options {
	if opts.HomeDir == "" {
		opts.HomeDir, _ = os.UserHomeDir()
	}
	if opts.BackupReserveBytes == 0 {
		opts.BackupReserveBytes = DefaultBackupReserveBytes
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	if opts.TrashFn == nil {
		opts.TrashFn = macos.TrashItem
	}
	if opts.DiskUsageFn == nil {
		opts.DiskUsageFn = macos.GetDiskUsage
	}
	if opts.RunningAppsFn == nil {
		opts.RunningAppsFn = macos.DetectRunningApps
	}
	if opts.CommandRunnerFn == nil {
		opts.CommandRunnerFn = runBoundedCommand
	}
	return opts
}

func resolveBackupRoot(p *plan.Plan, opts Options) string {
	var raw string
	if strings.TrimSpace(opts.BackupRoot) != "" {
		raw = strings.TrimSpace(opts.BackupRoot)
	} else if p != nil && strings.TrimSpace(p.BackupRoot) != "" {
		raw = strings.TrimSpace(p.BackupRoot)
	}
	if raw == "" {
		return ""
	}
	return filepath.Clean(expandHome(opts.HomeDir, raw))
}

func isFATOrExFAT(fsType string) bool {
	switch strings.ToLower(fsType) {
	case "exfat", "msdos", "fat32", "vfat":
		return true
	default:
		return false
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

func sanitizeSlug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return "item"
	}
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// ConfirmPrompt reads an interactive yes/no confirmation from r.
func ConfirmPrompt(r io.Reader, w io.Writer) bool {
	fmt.Fprint(w, "Confirm execution? Type 'yes' to proceed: ")
	sc := bufio.NewScanner(r)
	if !sc.Scan() {
		return false
	}
	ans := strings.TrimSpace(strings.ToLower(sc.Text()))
	return ans == "yes" || ans == "y"
}
