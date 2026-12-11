package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	stdpath "path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/northsea4/disklens/internal/config"
	"github.com/northsea4/disklens/internal/dossier"
	"github.com/northsea4/disklens/internal/executor"
	"github.com/northsea4/disklens/internal/macos"
	"github.com/northsea4/disklens/internal/plan"
	"github.com/northsea4/disklens/internal/rules"
	"github.com/northsea4/disklens/internal/scanner"
	"github.com/northsea4/disklens/internal/snapshot"
	qrcode "github.com/skip2/go-qrcode"
)

// all:dist ensures .gitkeep is included so fresh checkouts compile before `make build-web`.
//
//go:embed all:dist
var embeddedDist embed.FS

const (
	maxPlanBodyBytes = 2 << 20 // 2 MiB
	maxJSONBodyBytes = 256 << 10
	sessionCookie    = "disklens_session"
)

// Options configures the review HTTP server.
type Options struct {
	ConfigPath string
	DataDir    string
	HomeDir    string
	Port       int
	LAN        bool
	Token      string // Optional fixed token (used in tests; random 128-bit hex when empty & LAN=true)
	Version           string // Optional CLI app version exposed to Web UI
	Commit            string // Optional CLI build commit exposed to Web UI
	SkillSHA          string // Optional embedded SKILL.md short SHA256 exposed via /api/status
	DefaultSnapshotID string // Optional default snapshot ID pinned by `disklens serve --snapshot <id>`

	// OverviewFn optionally overrides live macOS system context collection (used in tests).
	OverviewFn func(home string, latest *snapshot.Snapshot) macos.SystemContext
}

type StatusResponse struct {
	Status            string `json:"status"`
	Version           string `json:"version"`
	Commit            string `json:"commit,omitempty"`
	SkillSHA          string `json:"skill_sha,omitempty"`
	LANMode           bool   `json:"lan_mode"`
	DefaultSnapshotID string `json:"default_snapshot_id,omitempty"`
}

type OverviewResponse struct {
	Hostname           string            `json:"hostname"`
	HomeDir            string            `json:"home_dir"`
	AppVersion         string            `json:"app_version,omitempty"`
	AppCommit          string            `json:"app_commit,omitempty"`
	DefaultSnapshotID  string            `json:"default_snapshot_id,omitempty"`
	RootDisk           macos.DiskUsage   `json:"root_disk"`
	ExternalVolumes    []macos.DiskUsage `json:"external_volumes"`
	FDA                macos.FDAStatus   `json:"fda"`
	APFSSnapshots      []string          `json:"apfs_snapshots"`
	RunningApps        []string          `json:"running_apps"`
	LatestSnapshot     *snapshot.Meta    `json:"latest_snapshot"`
	LatestFullSnapshot *snapshot.Meta    `json:"latest_full_snapshot,omitempty"`
	Snapshots          []snapshot.Meta   `json:"snapshots"`
	Config             OverviewConfig    `json:"config"`
	LANMode            bool              `json:"lan_mode"`
}

type OverviewConfig struct {
	BackupRoot   string   `json:"backup_root,omitempty"`
	ProjectRoots []string `json:"project_roots,omitempty"`
	MaxSnapshots int      `json:"max_snapshots"`
}

type ItemDTO struct {
	rules.ReviewItem
	ExistsOnDisk  bool   `json:"exists_on_disk"`
	Handled       bool   `json:"handled"`
	HandledAt     string `json:"handled_at,omitempty"`
	HandledAction string `json:"handled_action,omitempty"`
	ArchivePath   string `json:"archive_path,omitempty"`
}

type GrowthDirDTO struct {
	Path       string `json:"path"`
	PhysBytes  uint64 `json:"phys_bytes"`
	DeltaBytes int64  `json:"delta_bytes"`
	Files      uint64 `json:"files"`
	MTime      string `json:"mtime"`
	Depth      int    `json:"depth"`
}

type HistoryEntryDTO struct {
	plan.HistoryEntry
	ExistsOnDisk bool `json:"exists_on_disk"`
}

type ItemsStats struct {
	PendingCount  int    `json:"pending_count"`
	IgnoredCount  int    `json:"ignored_count"`
	WatchdogCount int    `json:"watchdog_count"`
	HandledCount  int    `json:"handled_count"`
	SafeBytes     uint64 `json:"safe_bytes"`
	ReviewBytes   uint64 `json:"review_bytes"`
	IgnoredBytes  uint64 `json:"ignored_bytes"`
}

type ItemsResponse struct {
	NeedsScan          bool              `json:"needs_scan"`
	SnapshotID         string            `json:"snapshot_id,omitempty"`
	PreviousSnapshotID string            `json:"previous_snapshot_id,omitempty"`
	SnapshotCreatedAt  string            `json:"snapshot_created_at,omitempty"`
	SnapshotScope      string            `json:"snapshot_scope,omitempty"`
	SnapshotTargets    []string          `json:"snapshot_targets,omitempty"`
	Items              []ItemDTO         `json:"items"`
	GrowthDirs         []GrowthDirDTO    `json:"growth_dirs"`
	History            []HistoryEntryDTO `json:"history"`
	Stats              ItemsStats        `json:"stats"`
}

// GenerateToken returns a 128-bit cryptographically random hex string.
func GenerateToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// DetectLANIP returns the best private IPv4 address for LAN mobile scanning.
func DetectLANIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return "127.0.0.1"
	}
	var fallback string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipNet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			if ip4.IsPrivate() {
				if strings.HasPrefix(iface.Name, "en") {
					return ip4.String()
				}
				if fallback == "" {
					fallback = ip4.String()
				}
			}
		}
	}
	if fallback != "" {
		return fallback
	}
	return "127.0.0.1"
}

// RenderQRCode renders a compact UTF-8 QR code for terminal display.
func RenderQRCode(targetURL string) (string, error) {
	q, err := qrcode.New(targetURL, qrcode.Medium)
	if err != nil {
		return "", err
	}
	return q.ToSmallString(false), nil
}

// NewHandler builds the read/review HTTP handler and returns (handler, activeToken, error).
// Strictly obeys ADR-0002: exposes zero deletion/execution endpoints.
func NewHandler(opts Options) (http.Handler, string, error) {
	if opts.HomeDir == "" {
		opts.HomeDir, _ = os.UserHomeDir()
	}
	if opts.ConfigPath == "" {
		opts.ConfigPath = config.DefaultConfigPath(opts.HomeDir)
	}
	if opts.DataDir == "" {
		opts.DataDir = config.DefaultDataDir(opts.HomeDir)
	}
	token := opts.Token
	if opts.LAN && token == "" {
		var err error
		token, err = GenerateToken()
		if err != nil {
			return nil, "", fmt.Errorf("generate lan token: %w", err)
		}
	}

	s := &server{
		opts:  opts,
		token: token,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/overview", s.handleOverview)
	mux.HandleFunc("/api/items", s.handleItems)
	mux.HandleFunc("/api/plan", s.handlePlan)
	mux.HandleFunc("/api/ignore", s.handleIgnore)
	mux.HandleFunc("/api/scan-exclude", s.handleScanExclude)
	mux.HandleFunc("/api/scan-include", s.handleScanInclude)
	mux.HandleFunc("/", s.handleSPA)

	return s.withSecurityHeaders(s.withAuth(s.withCSRFCheck(mux))), token, nil
}

// ListenAndServe starts the review server until ctx is cancelled.
func ListenAndServe(ctx context.Context, opts Options, out io.Writer) error {
	if opts.Port <= 0 {
		opts.Port = 8765
	}
	if out == nil {
		out = os.Stdout
	}
	handler, token, err := NewHandler(opts)
	if err != nil {
		return err
	}

	bindHost := "127.0.0.1"
	if opts.LAN {
		bindHost = "0.0.0.0"
	}
	addr := fmt.Sprintf("%s:%d", bindHost, opts.Port)

	// Force IPv4 listen so macOS reports EADDRINUSE instead of silently binding IPv6
	// alongside an existing IPv4 listener on the same port.
	ln, err := net.Listen("tcp4", addr)
	if err != nil {
		return fmt.Errorf("监听端口 %s 失败: %w", addr, err)
	}

	localURL := buildServerURL("127.0.0.1", opts.Port, token, opts.DefaultSnapshotID)
	if opts.LAN {
		lanIP := DetectLANIP()
		lanURL := buildServerURL(lanIP, opts.Port, token, opts.DefaultSnapshotID)
		fmt.Fprintln(out, "disklens 审核看板（局域网模式 — 仅限只读审核与保存计划，无任何删除接口）：")
		fmt.Fprintf(out, "  本机访问：%s\n", localURL)
		fmt.Fprintf(out, "  局域网  ：%s\n", lanURL)
		fmt.Fprintln(out, "  同一 Wi-Fi 下可用手机扫描下方二维码：")
		if qrStr, err := RenderQRCode(lanURL); err == nil {
			fmt.Fprintln(out, qrStr)
		}
	} else {
		fmt.Fprintln(out, "disklens 审核看板（仅限本机访问 — 仅限只读审核与保存计划，无任何删除接口）：")
		fmt.Fprintf(out, "  访问地址：%s\n", localURL)
	}
	fmt.Fprintln(out, "按 Ctrl+C 停止服务。")

	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		return srv.Shutdown(shutCtx)
	case err := <-errCh:
		return err
	}
}

type server struct {
	opts  Options
	token string
	mu    sync.Mutex
}

func (s *server) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *server) withCSRFCheck(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
				writeJSONError(w, http.StatusForbidden, "已拒绝跨站请求")
				return
			}
			if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || !sameOriginHost(u.Host, r.Host, !s.opts.LAN) {
					writeJSONError(w, http.StatusForbidden, "请求来源（Origin）不匹配，已拒绝")
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func sameOriginHost(originHost, reqHost string, allowLoopbackAlias bool) bool {
	if originHost == "" || reqHost == "" {
		return false
	}
	if strings.EqualFold(originHost, reqHost) {
		return true
	}
	if !allowLoopbackAlias {
		return false
	}
	oh, op := splitHostPortDefault(originHost)
	rh, rp := splitHostPortDefault(reqHost)
	return op == rp && isLoopbackHost(oh) && isLoopbackHost(rh)
}

func splitHostPortDefault(hostport string) (string, string) {
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		return h, p
	}
	return strings.Trim(hostport, "[]"), ""
}

func isLoopbackHost(h string) bool {
	return strings.EqualFold(h, "localhost") || h == "127.0.0.1" || h == "::1"
}

func (s *server) withAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.opts.LAN {
			next.ServeHTTP(w, r)
			return
		}
		qTok := r.URL.Query().Get("token")
		hTok := r.Header.Get("X-Disklens-Token")
		if hTok == "" {
			if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
				hTok = strings.TrimPrefix(auth, "Bearer ")
			}
		}
		cTok := ""
		if c, err := r.Cookie(sessionCookie); err == nil {
			cTok = c.Value
		}

		matched := false
		matchedQuery := false
		for _, cand := range []struct {
			val   string
			query bool
		}{
			{qTok, true},
			{hTok, false},
			{cTok, false},
		} {
			if cand.val != "" && subtle.ConstantTimeCompare([]byte(cand.val), []byte(s.token)) == 1 {
				matched = true
				matchedQuery = cand.query
				break
			}
		}

		if !matched {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeJSONError(w, http.StatusUnauthorized, "未授权：缺少或无效的局域网访问令牌")
				return
			}
			http.Error(w, "401 未授权：请扫描终端二维码或在链接中附带 ?token=... 打开审核看板。", http.StatusUnauthorized)
			return
		}

		if matchedQuery {
			http.SetCookie(w, &http.Cookie{
				Name:     sessionCookie,
				Value:    s.token,
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteStrictMode,
			})
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) collectOverview(home string, latest *snapshot.Snapshot) macos.SystemContext {
	if s.opts.OverviewFn != nil {
		return s.opts.OverviewFn(home, latest)
	}
	rootDisk, err := macos.GetDiskUsage("/System/Volumes/Data")
	if err != nil {
		rootDisk, _ = macos.GetDiskUsage("/")
	}
	sys := macos.SystemContext{
		HomeDir:         home,
		RootDisk:        rootDisk,
		ExternalVolumes: macos.ListExternalVolumes(),
		RunningApps:     macos.DetectRunningApps(),
	}
	if latest != nil {
		sys.Hostname = latest.System.Hostname
		if sys.Hostname == "" {
			sys.Hostname, _ = os.Hostname()
		}
		if latest.System.HomeDir != "" {
			sys.HomeDir = latest.System.HomeDir
		}
		sys.FDA = latest.System.FDA
		if len(sys.FDA.Checked) == 0 && !sys.FDA.Granted {
			sys.FDA = macos.CheckFDA(sys.HomeDir)
		}
		sys.APFSSnapshots = latest.System.APFSSnapshots
	} else {
		sys.Hostname, _ = os.Hostname()
		sys.FDA = macos.CheckFDA(home)
		sys.APFSSnapshots = macos.ListAPFSSnapshots()
	}
	return sys
}

func buildServerURL(host string, port int, token, snapshotID string) string {
	base := fmt.Sprintf("http://%s:%d", host, port)
	var params []string
	if token != "" {
		params = append(params, "token="+url.QueryEscape(token))
	}
	if snapshotID != "" {
		params = append(params, "snapshot="+url.QueryEscape(snapshotID))
	}
	if len(params) == 0 {
		return base
	}
	return base + "/?" + strings.Join(params, "&")
}

func (s *server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	writeJSON(w, http.StatusOK, StatusResponse{
		Status:            "ok",
		Version:           s.opts.Version,
		Commit:            s.opts.Commit,
		SkillSHA:          s.opts.SkillSHA,
		LANMode:           s.opts.LAN,
		DefaultSnapshotID: s.opts.DefaultSnapshotID,
	})
}

func (s *server) handleOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	cfg, err := config.Load(s.opts.ConfigPath)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	latest, err := snapshot.LoadLatest(s.opts.DataDir)
	if err != nil && !errors.Is(err, snapshot.ErrNoSnapshots) {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	metas, err := snapshot.ListMetas(s.opts.DataDir)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	sys := s.collectOverview(s.opts.HomeDir, latest)
	var latestMeta *snapshot.Meta
	if len(metas) > 0 {
		m := metas[0]
		latestMeta = &m
	}
	var latestFullMeta *snapshot.Meta
	for i := range metas {
		if metas[i].Scope == snapshot.ScopeFull {
			m := metas[i]
			latestFullMeta = &m
			break
		}
	}

	writeJSON(w, http.StatusOK, OverviewResponse{
		Hostname:           sys.Hostname,
		HomeDir:            sys.HomeDir,
		AppVersion:         s.opts.Version,
		AppCommit:          s.opts.Commit,
		DefaultSnapshotID:  s.opts.DefaultSnapshotID,
		RootDisk:           sys.RootDisk,
		ExternalVolumes:    nonNilDisks(sys.ExternalVolumes),
		FDA:                sys.FDA,
		APFSSnapshots:      nonNilStrings(sys.APFSSnapshots),
		RunningApps:        nonNilStrings(sys.RunningApps),
		LatestSnapshot:     latestMeta,
		LatestFullSnapshot: latestFullMeta,
		Snapshots:          nonNilMetas(metas),
		Config: OverviewConfig{
			BackupRoot:   cfg.BackupRoot,
			ProjectRoots: nonNilStrings(cfg.ProjectRoots),
			MaxSnapshots: cfg.MaxSnapshots,
		},
		LANMode: s.opts.LAN,
	})
}

func (s *server) handleItems(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
		return
	}
	cfg, err := config.Load(s.opts.ConfigPath)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	var current *snapshot.Snapshot
	querySnapID := strings.TrimSpace(r.URL.Query().Get("snapshot"))
	if querySnapID != "" {
		current, err = snapshot.LoadByID(s.opts.DataDir, querySnapID)
		if err != nil {
			if errors.Is(err, snapshot.ErrInvalidSnapshotID) {
				writeJSONError(w, http.StatusBadRequest, err.Error())
				return
			}
			if errors.Is(err, snapshot.ErrSnapshotNotFound) {
				writeJSONError(w, http.StatusNotFound, err.Error())
				return
			}
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
	} else if s.opts.DefaultSnapshotID != "" {
		current, err = snapshot.LoadByID(s.opts.DataDir, s.opts.DefaultSnapshotID)
		if err != nil {
			if errors.Is(err, snapshot.ErrSnapshotNotFound) || errors.Is(err, snapshot.ErrInvalidSnapshotID) {
				current, err = snapshot.LoadLatest(s.opts.DataDir)
			}
		}
	} else {
		current, err = snapshot.LoadLatest(s.opts.DataDir)
	}
	if err != nil {
		if errors.Is(err, snapshot.ErrNoSnapshots) {
			hist, herr := plan.LoadHistory(s.opts.DataDir)
			if herr != nil {
				writeJSONError(w, http.StatusInternalServerError, herr.Error())
				return
			}
			writeJSON(w, http.StatusOK, ItemsResponse{
				NeedsScan:  true,
				Items:      []ItemDTO{},
				GrowthDirs: []GrowthDirDTO{},
				History:    enrichHistory(s.opts.HomeDir, hist.Entries),
			})
			return
		}
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	prev, err := snapshot.LoadPreviousFor(s.opts.DataDir, current)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	deltas := snapshot.ComputeDirDeltas(prev, current)
	userRulesDir := filepath.Join(filepath.Dir(s.opts.ConfigPath), "rules")
	ruleList, err := rules.LoadAll(userRulesDir)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rawItems, _ := rules.Evaluate(current, deltas, cfg, ruleList)
	cached, err := dossier.LoadFindings(s.opts.DataDir)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	merged := dossier.MergeFindings(rawItems, current, deltas, cfg, cached)
	if current.EffectiveScope() == snapshot.ScopeTargeted {
		merged = dossier.AppendTargetedCandidates(merged, current, deltas, cfg, cached, 50)
	}

	hist, err := plan.LoadHistory(s.opts.DataDir)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}

	home := current.System.HomeDir
	if home == "" {
		home = s.opts.HomeDir
	}

	latestHistByID := make(map[string]plan.HistoryEntry)
	latestHistByPath := make(map[string]plan.HistoryEntry)
	for _, h := range hist.Entries {
		latestHistByID[h.ID] = h
		if h.DisplayPath != "" {
			latestHistByPath[h.DisplayPath] = h
		}
	}

	itemDTOs := make([]ItemDTO, 0, len(merged))
	var stats ItemsStats
	for _, it := range merged {
		exists := anyPathExists(home, it.DisplayPath, it.Paths)
		dto := ItemDTO{
			ReviewItem:   it,
			ExistsOnDisk: exists,
		}
		if he, ok := findHistoryMatch(it, latestHistByID, latestHistByPath); ok && he.Status == plan.HistoryCompleted {
			isCommandHandled := he.Action == plan.ActionCommand && current.CreatedAt != "" && isExecutedAfterSnapshot(he.ExecutedAt, current.CreatedAt)
			isPathHandled := he.Action != plan.ActionCommand && !exists
			if isCommandHandled || isPathHandled {
				dto.Handled = true
				dto.HandledAt = he.ExecutedAt
				dto.HandledAction = he.Action
				dto.ArchivePath = he.ArchivePath
			}
		}

		if dto.Handled {
			stats.HandledCount++
		} else if it.Ignored && it.WakeReason == "" {
			stats.IgnoredCount++
			stats.IgnoredBytes += it.PhysBytes
		} else {
			stats.PendingCount++
			if it.WakeReason != "" {
				stats.WatchdogCount++
			}
			switch it.Risk {
			case "safe":
				stats.SafeBytes += it.PhysBytes
			case "review", "backup":
				stats.ReviewBytes += it.PhysBytes
			}
		}
		itemDTOs = append(itemDTOs, dto)
	}

	prevID := ""
	if prev != nil {
		prevID = prev.ID
	}

	writeJSON(w, http.StatusOK, ItemsResponse{
		NeedsScan:          false,
		SnapshotID:         current.ID,
		PreviousSnapshotID: prevID,
		SnapshotCreatedAt:  current.CreatedAt,
		SnapshotScope:      current.EffectiveScope(),
		SnapshotTargets:    current.Targets,
		Items:              itemDTOs,
		GrowthDirs:         buildGrowthDirs(home, current.Scan.Dirs, deltas, 50),
		History:            enrichHistory(home, hist.Entries),
		Stats:              stats,
	})
}

func (s *server) handlePlan(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		p, _, err := plan.LoadPlan(s.opts.DataDir)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, p)
	case http.MethodPost:
		var p plan.Plan
		if !decodeJSONBody(w, r, maxPlanBodyBytes, "清理计划体积超过 2 MiB 上限", &p) {
			return
		}
		if err := s.validatePlanBoundaries(&p); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, exists, err := plan.LoadPlan(s.opts.DataDir); exists && err != nil {
			writeJSONError(w, http.StatusConflict, fmt.Sprintf("现有 plan.json 已损坏（拒绝覆盖，请先修复）: %v", err))
			return
		}
		if err := plan.SavePlan(s.opts.DataDir, &p); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, p)
	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
	}
}

func (s *server) validatePlanBoundaries(p *plan.Plan) error {
	if err := plan.ValidatePlan(p); err != nil {
		return err
	}
	if strings.TrimSpace(p.BackupRoot) != "" {
		if _, err := executor.CheckBackupRoot(s.opts.HomeDir, p.BackupRoot, p); err != nil {
			return err
		}
	}
	for _, it := range p.Items {
		if it.Action == plan.ActionKeep {
			continue
		}
		if it.Action == plan.ActionCommand {
			if !executor.IsCommandAllowed(it.Command) {
				return fmt.Errorf("条目 %q 的命令 %q 不在硬编码白名单内", it.ID, it.Command)
			}
			continue
		}
		for _, rawP := range plan.ConcretePaths(it) {
			if err := executor.CheckRedline(s.opts.HomeDir, rawP); err != nil {
				return fmt.Errorf("条目 %q 触发红线拦截：%w", it.ID, err)
			}
		}
	}
	return nil
}

func (s *server) handleIgnore(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg, err := config.Load(s.opts.ConfigPath)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ignore":       nonNilIgnores(cfg.Ignore),
			"scan_exclude": nonNilStrings(cfg.ScanExclude),
			"scan_include": nonNilStrings(cfg.ScanInclude),
		})
	case http.MethodPost:
		var rule config.IgnoreRule
		if !decodeJSONBody(w, r, maxJSONBodyBytes, "请求体过大", &rule) {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		cfg, err := config.Load(s.opts.ConfigPath)
		if err != nil {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		if err := cfg.AddIgnore(rule); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := config.Save(s.opts.ConfigPath, cfg); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ignore": nonNilIgnores(cfg.Ignore),
		})
	case http.MethodDelete:
		match := strings.TrimSpace(r.URL.Query().Get("match"))
		if match == "" && r.Body != nil && r.ContentLength != 0 {
			var body struct {
				Match string `json:"match"`
			}
			if !decodeJSONBody(w, r, maxJSONBodyBytes, "请求体过大", &body) {
				return
			}
			match = strings.TrimSpace(body.Match)
		}
		if match == "" {
			writeJSONError(w, http.StatusBadRequest, "缺少必填参数 match")
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		cfg, err := config.Load(s.opts.ConfigPath)
		if err != nil {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		if !cfg.RemoveIgnore(match) {
			writeJSONError(w, http.StatusNotFound, fmt.Sprintf("未找到忽略规则 %q", match))
			return
		}
		if err := config.Save(s.opts.ConfigPath, cfg); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ignore": nonNilIgnores(cfg.Ignore),
		})
	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
	}
}

func (s *server) handleScanExclude(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg, err := config.Load(s.opts.ConfigPath)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"scan_exclude": nonNilStrings(cfg.ScanExclude),
		})
	case http.MethodPost:
		var body struct {
			Path string `json:"path"`
		}
		if !decodeJSONBody(w, r, maxJSONBodyBytes, "请求体过大", &body) {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		cfg, err := config.Load(s.opts.ConfigPath)
		if err != nil {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		if err := cfg.AddScanExclude(body.Path); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := config.Save(s.opts.ConfigPath, cfg); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"scan_exclude": nonNilStrings(cfg.ScanExclude),
		})
	case http.MethodDelete:
		p := strings.TrimSpace(r.URL.Query().Get("path"))
		if p == "" && r.Body != nil && r.ContentLength != 0 {
			var body struct {
				Path string `json:"path"`
			}
			if !decodeJSONBody(w, r, maxJSONBodyBytes, "请求体过大", &body) {
				return
			}
			p = strings.TrimSpace(body.Path)
		}
		if p == "" {
			writeJSONError(w, http.StatusBadRequest, "缺少必填参数 path")
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		cfg, err := config.Load(s.opts.ConfigPath)
		if err != nil {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		if !cfg.RemoveScanExclude(p) {
			writeJSONError(w, http.StatusNotFound, fmt.Sprintf("未找到扫描跳过路径 %q", p))
			return
		}
		if err := config.Save(s.opts.ConfigPath, cfg); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"scan_exclude": nonNilStrings(cfg.ScanExclude),
		})
	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
	}
}

func (s *server) handleScanInclude(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg, err := config.Load(s.opts.ConfigPath)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"scan_include": nonNilStrings(cfg.ScanInclude),
		})
	case http.MethodPost:
		var body struct {
			Path string `json:"path"`
		}
		if !decodeJSONBody(w, r, maxJSONBodyBytes, "请求体过大", &body) {
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		cfg, err := config.Load(s.opts.ConfigPath)
		if err != nil {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		if err := cfg.AddScanInclude(body.Path); err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		if err := config.Save(s.opts.ConfigPath, cfg); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"scan_include": nonNilStrings(cfg.ScanInclude),
		})
	case http.MethodDelete:
		p := strings.TrimSpace(r.URL.Query().Get("path"))
		if p == "" && r.Body != nil && r.ContentLength != 0 {
			var body struct {
				Path string `json:"path"`
			}
			if !decodeJSONBody(w, r, maxJSONBodyBytes, "请求体过大", &body) {
				return
			}
			p = strings.TrimSpace(body.Path)
		}
		if p == "" {
			writeJSONError(w, http.StatusBadRequest, "缺少必填参数 path")
			return
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		cfg, err := config.Load(s.opts.ConfigPath)
		if err != nil {
			writeJSONError(w, http.StatusConflict, err.Error())
			return
		}
		if !cfg.RemoveScanInclude(p) {
			writeJSONError(w, http.StatusNotFound, fmt.Sprintf("未找到额外扫描路径 %q", p))
			return
		}
		if err := config.Save(s.opts.ConfigPath, cfg); err != nil {
			writeJSONError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"scan_include": nonNilStrings(cfg.ScanInclude),
		})
	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "不支持的请求方法")
	}
}

func (s *server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeJSONError(w, http.StatusNotFound, "接口不存在")
		return
	}
	sub, err := fs.Sub(embeddedDist, "dist")
	if err != nil {
		http.Error(w, "内置前端资源不可用", http.StatusInternalServerError)
		return
	}

	reqPath := strings.TrimPrefix(stdpath.Clean("/"+r.URL.Path), "/")
	if reqPath == "" || reqPath == "." {
		reqPath = "index.html"
	}

	if reqPath != ".gitkeep" {
		if data, err := fs.ReadFile(sub, reqPath); err == nil {
			serveStaticBytes(w, r, reqPath, data)
			return
		}
	}

	// Don't serve HTML fallback for missing asset requests
	if strings.HasPrefix(reqPath, "assets/") {
		http.NotFound(w, r)
		return
	}

	// SPA fallback to index.html
	data, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		http.Error(w, "Web 看板静态资源尚未构建，请先运行 `make build`。", http.StatusServiceUnavailable)
		return
	}
	serveStaticBytes(w, r, "index.html", data)
}

func serveStaticBytes(w http.ResponseWriter, r *http.Request, name string, data []byte) {
	if ctype := mime.TypeByExtension(filepath.Ext(name)); ctype != "" {
		w.Header().Set("Content-Type", ctype)
	}
	if name == "index.html" {
		w.Header().Set("Cache-Control", "no-store")
	} else if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

func findHistoryMatch(it rules.ReviewItem, byID, byPath map[string]plan.HistoryEntry) (plan.HistoryEntry, bool) {
	var best plan.HistoryEntry
	var found bool
	consider := func(he plan.HistoryEntry) {
		if !found || isExecutedAfterSnapshot(he.ExecutedAt, best.ExecutedAt) {
			best = he
			found = true
		}
	}
	if he, ok := byID[it.ID]; ok {
		consider(he)
	}
	if he, ok := byPath[it.DisplayPath]; ok {
		consider(he)
	}
	for _, p := range it.Paths {
		if he, ok := byPath[p]; ok {
			consider(he)
		}
	}
	return best, found
}

func anyPathExists(home, displayPath string, paths []string) bool {
	cands := plan.ConcretePaths(plan.PlanEntry{DisplayPath: displayPath, Paths: paths})
	for _, p := range cands {
		abs := expandHome(home, p)
		if _, err := os.Lstat(abs); err == nil {
			return true
		}
	}
	return false
}

func enrichHistory(home string, entries []plan.HistoryEntry) []HistoryEntryDTO {
	out := make([]HistoryEntryDTO, 0, len(entries))
	// Return newest first for dashboard display
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		out = append(out, HistoryEntryDTO{
			HistoryEntry: e,
			ExistsOnDisk: anyPathExists(home, e.DisplayPath, e.Paths),
		})
	}
	return out
}

func buildGrowthDirs(home string, dirs []scanner.DirEntry, deltas map[string]int64, limit int) []GrowthDirDTO {
	skip := map[string]bool{
		"/": true, "/Applications": true, "/Library": true, "/opt": true, "/private": true, "/private/var": true, "/private/tmp": true,
		home: true,
		filepath.Join(home, "Library"):                     true,
		filepath.Join(home, "Library/Application Support"): true,
		filepath.Join(home, "Library/Caches"):              true,
		filepath.Join(home, "Library/Containers"):          true,
		filepath.Join(home, "Library/Group Containers"):    true,
	}
	var out []GrowthDirDTO
	for _, d := range dirs {
		if skip[d.Path] {
			continue
		}
		delta := deltas[d.Path]
		if delta <= 0 {
			continue
		}
		out = append(out, GrowthDirDTO{
			Path:       contractHome(home, d.Path),
			PhysBytes:  d.Phys,
			DeltaBytes: delta,
			Files:      d.Files,
			MTime:      time.Unix(d.MTime, 0).Format("2006-01-02"),
			Depth:      d.Depth,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DeltaBytes != out[j].DeltaBytes {
			return out[i].DeltaBytes > out[j].DeltaBytes
		}
		return out[i].PhysBytes > out[j].PhysBytes
	})
	if len(out) > limit {
		out = out[:limit]
	}
	if out == nil {
		out = []GrowthDirDTO{}
	}
	return out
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
	if home != "" && strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}

func nonNilDisks(in []macos.DiskUsage) []macos.DiskUsage {
	if in == nil {
		return []macos.DiskUsage{}
	}
	return in
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func nonNilIgnores(in []config.IgnoreRule) []config.IgnoreRule {
	if in == nil {
		return []config.IgnoreRule{}
	}
	return in
}

func nonNilMetas(in []snapshot.Meta) []snapshot.Meta {
	if in == nil {
		return []snapshot.Meta{}
	}
	return in
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, maxBytes int64, tooLargeMsg string, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, tooLargeMsg)
			return false
		}
		writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("无效的 JSON 请求体: %v", err))
		return false
	}
	return true
}

func isExecutedAfterSnapshot(executedAt, snapshotCreatedAt string) bool {
	if et, err1 := time.Parse(time.RFC3339Nano, executedAt); err1 == nil {
		if st, err2 := time.Parse(time.RFC3339Nano, snapshotCreatedAt); err2 == nil {
			return !et.Before(st)
		}
	}
	return executedAt >= snapshotCreatedAt
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
