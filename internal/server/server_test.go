package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/northsea4/disklens/internal/config"
	"github.com/northsea4/disklens/internal/dossier"
	"github.com/northsea4/disklens/internal/macos"
	"github.com/northsea4/disklens/internal/plan"
	"github.com/northsea4/disklens/internal/rules"
	"github.com/northsea4/disklens/internal/scanner"
	"github.com/northsea4/disklens/internal/snapshot"
)

func setupTestServerEnv(t *testing.T, lan bool) (http.Handler, string, string, string, string) {
	t.Helper()
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgPath := filepath.Join(tmp, "config.yaml")
	dataDir := filepath.Join(tmp, "data")

	brewCache := filepath.Join(home, "Library/Caches/Homebrew")
	if err := os.MkdirAll(brewCache, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(cfgPath, config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}

	snap1 := &snapshot.Snapshot{
		ID:        "2026-12-06T10-00-00",
		CreatedAt: "2026-12-06T10:00:00+08:00",
		System: macos.SystemContext{
			Hostname: "test-mac",
			HomeDir:  home,
			RootDisk: macos.DiskUsage{Path: "/", FSType: "apfs", TotalBytes: 500 << 30, UsedBytes: 300 << 30, FreeBytes: 200 << 30, UsedPct: 60},
		},
		Scan: scanner.ScanResult{
			TotalPhys: 1 << 30,
			Dirs: []scanner.DirEntry{
				{Path: brewCache, Phys: 1 << 30, Files: 20, MTime: 1700000000},
			},
		},
	}
	snap2 := &snapshot.Snapshot{
		ID:        "2026-12-06T12-00-00",
		CreatedAt: "2026-12-06T12:00:00+08:00",
		System: macos.SystemContext{
			Hostname: "test-mac",
			HomeDir:  home,
			RootDisk: macos.DiskUsage{Path: "/", FSType: "apfs", TotalBytes: 500 << 30, UsedBytes: 310 << 30, FreeBytes: 190 << 30, UsedPct: 62},
		},
		Scan: scanner.ScanResult{
			TotalPhys: 2 << 30,
			Dirs: []scanner.DirEntry{
				{Path: brewCache, Phys: 2 << 30, Files: 40, MTime: 1700001000},
			},
		},
	}
	if _, err := snapshot.Save(dataDir, snap1, 20); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshot.Save(dataDir, snap2, 20); err != nil {
		t.Fatal(err)
	}

	h, tok, err := NewHandler(Options{
		ConfigPath: cfgPath,
		DataDir:    dataDir,
		HomeDir:    home,
		LAN:        lan,
		Version:    "v0.1.0-test",
		Commit:     "abc1234",
		SkillSHA:   "1234abcd",
		OverviewFn: func(hm string, latest *snapshot.Snapshot) macos.SystemContext {
			return macos.SystemContext{
				Hostname: "test-mac",
				HomeDir:  hm,
				RootDisk: macos.DiskUsage{Path: "/", FSType: "apfs", TotalBytes: 500 << 30, UsedBytes: 310 << 30, FreeBytes: 190 << 30, UsedPct: 62},
				ExternalVolumes: []macos.DiskUsage{
					{Path: "/Volumes/T7", FSType: "exfat", TotalBytes: 1000 << 30, FreeBytes: 400 << 30},
				},
			}
		},
	})
	if err != nil {
		t.Fatalf("NewHandler failed: %v", err)
	}
	return h, tok, cfgPath, dataDir, brewCache
}

func TestLANTokensAndCookies(t *testing.T) {
	h, tok, _, _, _ := setupTestServerEnv(t, true)
	if len(tok) != 32 {
		t.Fatalf("expected 128-bit hex token (32 chars), got %q", tok)
	}

	// Missing token -> 401
	req := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// Wrong token -> 401
	req = httptest.NewRequest(http.MethodGet, "/api/overview?token=wrong", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 with wrong token, got %d", rec.Code)
	}

	// Valid query token -> 200 + HttpOnly SameSite=Strict cookie
	req = httptest.NewRequest(http.MethodGet, "/api/overview?token="+tok, nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid query token, got %d (%s)", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	var sessCookie *http.Cookie
	for _, c := range cookies {
		if c.Name == sessionCookie {
			sessCookie = c
		}
	}
	if sessCookie == nil || !sessCookie.HttpOnly || sessCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("expected HttpOnly SameSite=Strict session cookie, got %+v", sessCookie)
	}

	// Follow-up request with cookie only -> 200
	req2 := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	req2.AddCookie(sessCookie)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 with session cookie, got %d (%s)", rec2.Code, rec2.Body.String())
	}
}

func TestPlanSaveReadAndHistoryHandledState(t *testing.T) {
	h, _, _, dataDir, brewCache := setupTestServerEnv(t, false)

	// Save plan
	payload := `{"version":1,"backup_root":"/Volumes/T7","items":[{"id":"homebrew-cache","title":"Homebrew","action":"trash","path":"~/Library/Caches/Homebrew","paths":["~/Library/Caches/Homebrew"],"phys_bytes":2147483648}]}`
	req := httptest.NewRequest(http.MethodPost, "/api/plan", strings.NewReader(payload))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/plan failed: %d %s", rec.Code, rec.Body.String())
	}

	// Read plan back
	req = httptest.NewRequest(http.MethodGet, "/api/plan", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/plan failed: %d", rec.Code)
	}
	var got plan.Plan
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 1 || got.BackupRoot != "/Volumes/T7" || got.UpdatedAt == "" {
		t.Fatalf("unexpected plan readback: %+v", got)
	}

	// Reject redline non-keep plan
	badPayload := `{"version":1,"items":[{"id":"redline-wechat","risk":"redline","title":"WeChat","action":"trash","path":"~/Library/Containers/com.tencent.xinWeChat","paths":["~/Library/Containers/com.tencent.xinWeChat"]}]}`
	req = httptest.NewRequest(http.MethodPost, "/api/plan", strings.NewReader(badPayload))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for redline trash in plan, got %d", rec.Code)
	}

	// Simulate executed history + directory removed from disk -> item moves to handled
	if err := os.RemoveAll(brewCache); err != nil {
		t.Fatal(err)
	}
	if err := plan.AppendHistory(dataDir, []plan.HistoryEntry{
		{
			ID:          "homebrew-cache",
			Title:       "Homebrew",
			Action:      plan.ActionTrash,
			DisplayPath: "~/Library/Caches/Homebrew",
			Paths:       []string{"~/Library/Caches/Homebrew"},
			PhysBytes:   2 << 30,
			ExecutedAt:  "2026-12-06T12:05:00+08:00",
			Status:      plan.HistoryCompleted,
		},
	}); err != nil {
		t.Fatal(err)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/items", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/items failed: %d %s", rec.Code, rec.Body.String())
	}
	var itemsResp ItemsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &itemsResp); err != nil {
		t.Fatal(err)
	}
	if itemsResp.Stats.HandledCount != 1 || len(itemsResp.Items) != 1 || !itemsResp.Items[0].Handled {
		t.Fatalf("expected handled homebrew item, got stats=%+v items=%+v", itemsResp.Stats, itemsResp.Items)
	}
}

func TestIgnoreAndScanExcludeEndpoints(t *testing.T) {
	h, _, cfgPath, _, _ := setupTestServerEnv(t, false)

	// Add ignore
	body := bytes.NewBufferString(`{"match":"~/Library/Caches/Homebrew","type":"exact","reason":"keep cache","warn_above_gb":5}`)
	req := httptest.NewRequest(http.MethodPost, "/api/ignore", body)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/ignore failed: %d %s", rec.Code, rec.Body.String())
	}

	// Reject invalid ignore type
	badBody := bytes.NewBufferString(`{"match":"~/foo","type":"regex"}`)
	req = httptest.NewRequest(http.MethodPost, "/api/ignore", badBody)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid ignore type, got %d", rec.Code)
	}

	// Delete ignore
	req = httptest.NewRequest(http.MethodDelete, "/api/ignore?match=~/Library/Caches/Homebrew", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/ignore failed: %d %s", rec.Code, rec.Body.String())
	}

	// Add & delete scan_exclude
	req = httptest.NewRequest(http.MethodPost, "/api/scan-exclude", bytes.NewBufferString(`{"path":"~/Movies/BigRaw"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/scan-exclude failed: %d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodDelete, "/api/scan-exclude?path=~/Movies/BigRaw", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/scan-exclude failed: %d %s", rec.Code, rec.Body.String())
	}

	// Corrupted config.yaml refuses overwrite (returns 409)
	if err := os.WriteFile(cfgPath, []byte("ignore: [broken: {"), 0o644); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/ignore", bytes.NewBufferString(`{"match":"~/x","type":"exact"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on corrupted config.yaml, got %d", rec.Code)
	}
}

func TestOverviewPlanLimitAndQR(t *testing.T) {
	h, _, _, _, _ := setupTestServerEnv(t, false)

	// Overview returns snapshots list + external volumes
	req := httptest.NewRequest(http.MethodGet, "/api/overview", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/overview failed: %d %s", rec.Code, rec.Body.String())
	}
	var ov OverviewResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &ov); err != nil {
		t.Fatal(err)
	}
	if len(ov.Snapshots) != 2 || len(ov.ExternalVolumes) != 1 || ov.LatestSnapshot == nil {
		t.Fatalf("unexpected overview response: %+v", ov)
	}
	if ov.AppVersion != "v0.1.0-test" || ov.AppCommit != "abc1234" {
		t.Fatalf("expected app version metadata in overview, got version=%q commit=%q", ov.AppVersion, ov.AppCommit)
	}

	// GET /api/status exposes running server version & commit
	req = httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/status failed: %d %s", rec.Code, rec.Body.String())
	}
	var st StatusResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Status != "ok" || st.Version != "v0.1.0-test" || st.Commit != "abc1234" || st.SkillSHA != "1234abcd" || st.LANMode {
		t.Fatalf("unexpected /api/status response: %+v", st)
	}
	// POST /api/status rejected with 405
	req = httptest.NewRequest(http.MethodPost, "/api/status", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST /api/status, got %d", rec.Code)
	}

	// Plan > 2 MiB rejected with 413
	huge := `{"version":1,"items":[{"id":"x","title":"` + strings.Repeat("a", (2<<20)+100) + `","action":"keep","path":"~/a"}]}`
	req = httptest.NewRequest(http.MethodPost, "/api/plan", strings.NewReader(huge))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >2MiB plan, got %d", rec.Code)
	}

	// QR code renders cleanly
	qr, err := RenderQRCode("http://192.168.1.5:8765/?token=0123456789abcdef0123456789abcdef")
	if err != nil || len(qr) < 20 {
		t.Fatalf("expected rendered QR code, got err=%v len=%d", err, len(qr))
	}

	// SPA root returns built index.html (200) or 503 if web/dist hasn't been built yet
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK && rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unexpected status on /: %d", rec.Code)
	}
	if rec.Code == http.StatusOK && !strings.Contains(rec.Body.String(), "root") {
		t.Fatalf("expected SPA HTML root element, got %s", rec.Body.String())
	}
}

func TestServerSecurityBoundariesAndConcurrency(t *testing.T) {
	h, _, cfgPath, dataDir, _ := setupTestServerEnv(t, false)

	// 1. POST /api/plan rejects case-folded redline path even if risk="safe", and rejects non-whitelisted commands
	for _, bad := range []string{
		`{"version":1,"items":[{"id":"ssh","risk":"safe","title":"SSH","action":"trash","path":"~/.SSH","paths":["~/.SSH"]}]}`,
		`{"version":1,"items":[{"id":"evil-cmd","risk":"safe","title":"Cmd","action":"command","command":"rm -rf /"}]}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/plan", strings.NewReader(bad))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for bad plan %s, got %d (%s)", bad, rec.Code, rec.Body.String())
		}
	}

	// 2. CSRF / Origin checks on POST/DELETE
	req := httptest.NewRequest(http.MethodPost, "/api/ignore", strings.NewReader(`{"match":"~/foo","type":"exact"}`))
	req.Host = "127.0.0.1:8765"
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin POST, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/ignore?match=~/foo", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for Sec-Fetch-Site cross-site, got %d", rec.Code)
	}

	// Loopback localhost<->127.0.0.1 on same port allowed in non-LAN mode
	req = httptest.NewRequest(http.MethodPost, "/api/ignore", strings.NewReader(`{"match":"~/foo-loop","type":"exact"}`))
	req.Host = "127.0.0.1:8765"
	req.Header.Set("Origin", "http://localhost:8765")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for local loopback origin, got %d (%s)", rec.Code, rec.Body.String())
	}

	// 3. Oversized JSON on /api/ignore returns 413
	oversized := `{"match":"` + strings.Repeat("x", (256<<10)+100) + `","type":"exact"}`
	req = httptest.NewRequest(http.MethodPost, "/api/ignore", strings.NewReader(oversized))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on oversized /api/ignore, got %d", rec.Code)
	}

	// 4. Concurrent ignore additions under -race must preserve config.yaml integrity and not lose rules
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload := `{"match":"~/dev/item-` + string(rune('a'+idx)) + `","type":"exact"}`
			r := httptest.NewRequest(http.MethodPost, "/api/ignore", strings.NewReader(payload))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Errorf("concurrent POST /api/ignore[%d] failed: %d %s", idx, w.Code, w.Body.String())
			}
		}(i)
	}
	wg.Wait()
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatalf("config.Load after concurrent writes failed: %v", err)
	}
	if len(cfg.Ignore) < 8 {
		t.Fatalf("expected all 8 concurrent ignore rules persisted, got %d", len(cfg.Ignore))
	}

	// 5. Corrupted plan.json refuses overwrite via POST /api/plan (409)
	if err := os.WriteFile(plan.PlanPath(dataDir), []byte("{corrupt"), 0o644); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/plan", strings.NewReader(`{"version":1,"items":[]}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 when overwriting corrupted plan.json, got %d", rec.Code)
	}
}

func TestHandleItemsTimezoneComparisonAndLatestFailedStatus(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgPath := filepath.Join(tmp, "config.yaml")
	dataDir := filepath.Join(tmp, "data")
	if err := config.Save(cfgPath, config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	snap := &snapshot.Snapshot{
		ID:        "2026-12-06T12-00-00",
		CreatedAt: "2026-12-06T12:00:00+08:00", // = 2026-12-06T04:00:00Z
		System: macos.SystemContext{
			Hostname: "test-mac",
			HomeDir:  home,
			RootDisk: macos.DiskUsage{Path: "/", FSType: "apfs", TotalBytes: 500 << 30, UsedBytes: 300 << 30, FreeBytes: 200 << 30, UsedPct: 60},
		},
		Scan: scanner.ScanResult{
			TotalPhys: 400 << 20,
			Dirs: []scanner.DirEntry{
				{Path: filepath.Join(home, "Library/pnpm"), Phys: 200 << 20, Files: 50, MTime: 1700000000},
				{Path: filepath.Join(home, "go/pkg/mod"), Phys: 200 << 20, Files: 50, MTime: 1700000000},
			},
		},
	}
	if _, err := snapshot.Save(dataDir, snap, 20); err != nil {
		t.Fatal(err)
	}
	h, _, err := NewHandler(Options{
		ConfigPath: cfgPath,
		DataDir:    dataDir,
		HomeDir:    home,
		OverviewFn: func(hm string, latest *snapshot.Snapshot) macos.SystemContext {
			return macos.SystemContext{HomeDir: hm}
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Record completed pnpm at 04:05:00Z (after 12:00:00+08:00 despite lexicographical string order),
	// and go-modcache completed then later failed so latest status is failed.
	if err := plan.AppendHistory(dataDir, []plan.HistoryEntry{
		{
			ID:         "pnpm-store-prune",
			Title:      "pnpm",
			Action:     plan.ActionCommand,
			Command:    "pnpm store prune",
			ExecutedAt: "2026-12-06T04:05:00Z",
			Status:     plan.HistoryCompleted,
		},
		{
			ID:         "go-modcache",
			Title:      "go clean",
			Action:     plan.ActionCommand,
			Command:    "go clean -modcache",
			ExecutedAt: "2026-12-06T04:06:00Z",
			Status:     plan.HistoryCompleted,
		},
		{
			ID:         "go-modcache",
			Title:      "go clean",
			Action:     plan.ActionCommand,
			Command:    "go clean -modcache",
			ExecutedAt: "2026-12-06T04:07:00Z",
			Status:     plan.HistoryFailed,
			Error:      "exit 1",
		},
	}); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/items failed: %d", rec.Code)
	}
	var resp ItemsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]ItemDTO, len(resp.Items))
	for _, it := range resp.Items {
		byID[it.ID] = it
	}
	if !byID["pnpm-store-prune"].Handled {
		t.Fatalf("expected pnpm-store-prune (04:05Z > 12:00+08:00) to be Handled=true, got %+v", byID["pnpm-store-prune"])
	}
	if byID["go-modcache"].Handled {
		t.Fatalf("expected go-modcache (latest failed) to be Handled=false, got %+v", byID["go-modcache"])
	}

	// Reject backup_root overlapping cleanup path or pointing at redline, and reject duplicate item IDs
	for _, bad := range []string{
		`{"version":1,"backup_root":"~/.ssh","items":[{"id":"c1","title":"C1","action":"backup_then_trash","path":"~/Library/Caches/A","paths":["~/Library/Caches/A"]}]}`,
		`{"version":1,"backup_root":"~/Library/Caches/A/sub","items":[{"id":"c1","title":"C1","action":"backup_then_trash","path":"~/Library/Caches/A","paths":["~/Library/Caches/A"]}]}`,
		`{"version":1,"items":[{"id":"dup","title":"A","action":"trash","path":"~/Library/Caches/A","paths":["~/Library/Caches/A"]},{"id":"dup","title":"B","action":"trash","path":"~/Library/Caches/B","paths":["~/Library/Caches/B"]}]}`,
	} {
		reqBad := httptest.NewRequest(http.MethodPost, "/api/plan", strings.NewReader(bad))
		recBad := httptest.NewRecorder()
		h.ServeHTTP(recBad, reqBad)
		if recBad.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid plan %s, got %d (%s)", bad, recBad.Code, recBad.Body.String())
		}
	}

	// findHistoryMatch picks newer path record over stale ID record
	matched, ok := findHistoryMatch(
		rules.ReviewItem{ID: "old-id", DisplayPath: "~/Library/Caches/X"},
		map[string]plan.HistoryEntry{"old-id": {ID: "old-id", ExecutedAt: "2026-12-06T04:00:00Z", Status: plan.HistoryCompleted}},
		map[string]plan.HistoryEntry{"~/Library/Caches/X": {ID: "new-id", ExecutedAt: "2026-12-06T05:00:00Z", Status: plan.HistoryFailed}},
	)
	if !ok || matched.Status != plan.HistoryFailed {
		t.Fatalf("expected newer path history entry to win over older ID entry, got %+v (ok=%v)", matched, ok)
	}
}

func TestListenAndServeLANFailsWhenIPv4PortOccupied(t *testing.T) {
	occupied, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatalf("listen occupied tcp4 port: %v", err)
	}
	defer occupied.Close()

	port := occupied.Addr().(*net.TCPAddr).Port
	tmp := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	var out bytes.Buffer
	err = ListenAndServe(ctx, Options{
		ConfigPath: filepath.Join(tmp, "config.yaml"),
		DataDir:    filepath.Join(tmp, "data"),
		HomeDir:    filepath.Join(tmp, "home"),
		Port:       port,
		LAN:        true,
	}, &out)
	if err == nil {
		t.Fatalf("expected EADDRINUSE when IPv4 port %d is already occupied, got nil (output=%q)", port, out.String())
	}
	if !errors.Is(err, syscall.EADDRINUSE) {
		t.Fatalf("expected syscall.EADDRINUSE, got: %v", err)
	}
}

func TestScanIncludeEndpointAndIgnoreList(t *testing.T) {
	h, _, cfgPath, _, _ := setupTestServerEnv(t, false)

	// GET /api/ignore includes scan_include as an empty JSON array
	req := httptest.NewRequest(http.MethodGet, "/api/ignore", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/ignore failed: %d %s", rec.Code, rec.Body.String())
	}
	var ignoreResp struct {
		Ignore      []config.IgnoreRule `json:"ignore"`
		ScanExclude []string            `json:"scan_exclude"`
		ScanInclude []string            `json:"scan_include"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ignoreResp); err != nil {
		t.Fatalf("decode /api/ignore: %v", err)
	}
	if ignoreResp.ScanInclude == nil || len(ignoreResp.ScanInclude) != 0 {
		t.Fatalf("expected empty non-nil scan_include in /api/ignore, got %#v", ignoreResp.ScanInclude)
	}

	// GET /api/scan-include returns empty list initially
	req = httptest.NewRequest(http.MethodGet, "/api/scan-include", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/scan-include failed: %d %s", rec.Code, rec.Body.String())
	}

	// POST /api/scan-include with empty path -> 400
	req = httptest.NewRequest(http.MethodPost, "/api/scan-include", bytes.NewBufferString(`{"path":"   "}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty scan_include path, got %d (%s)", rec.Code, rec.Body.String())
	}

	// POST /api/scan-include normal add
	req = httptest.NewRequest(http.MethodPost, "/api/scan-include", bytes.NewBufferString(`{"path":"/opt/data"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/scan-include failed: %d %s", rec.Code, rec.Body.String())
	}
	var incResp struct {
		ScanInclude []string `json:"scan_include"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &incResp); err != nil {
		t.Fatalf("decode POST /api/scan-include: %v", err)
	}
	if len(incResp.ScanInclude) != 1 || incResp.ScanInclude[0] != "/opt/data" {
		t.Fatalf("expected [/opt/data], got %#v", incResp.ScanInclude)
	}

	// GET /api/ignore reflects added scan_include
	req = httptest.NewRequest(http.MethodGet, "/api/ignore", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/ignore failed: %d", rec.Code)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &ignoreResp); err != nil {
		t.Fatalf("decode /api/ignore: %v", err)
	}
	if len(ignoreResp.ScanInclude) != 1 || ignoreResp.ScanInclude[0] != "/opt/data" {
		t.Fatalf("expected /api/ignore scan_include=[/opt/data], got %#v", ignoreResp.ScanInclude)
	}

	// DELETE /api/scan-include with empty path -> 400
	req = httptest.NewRequest(http.MethodDelete, "/api/scan-include", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing path on DELETE /api/scan-include, got %d", rec.Code)
	}

	// DELETE /api/scan-include non-existent -> 404
	req = httptest.NewRequest(http.MethodDelete, "/api/scan-include?path=/not/found", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown scan_include path, got %d", rec.Code)
	}

	// DELETE /api/scan-include existing -> 200
	req = httptest.NewRequest(http.MethodDelete, "/api/scan-include?path=/opt/data", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/scan-include failed: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &incResp); err != nil {
		t.Fatalf("decode DELETE /api/scan-include: %v", err)
	}
	if len(incResp.ScanInclude) != 0 {
		t.Fatalf("expected empty scan_include after delete, got %#v", incResp.ScanInclude)
	}

	// Corrupted config.yaml refuses overwrite (409) and preserves original bytes
	corruptContent := "scan_include: [broken: {"
	if err := os.WriteFile(cfgPath, []byte(corruptContent), 0o644); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/scan-include", bytes.NewBufferString(`{"path":"/opt/extra"}`))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on corrupted config.yaml for POST /api/scan-include, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodDelete, "/api/scan-include?path=/opt/extra", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on corrupted config.yaml for DELETE /api/scan-include, got %d", rec.Code)
	}
	rawCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(rawCfg) != corruptContent {
		t.Fatalf("corrupted config.yaml was overwritten: got %q", string(rawCfg))
	}

	// CSRF check blocks cross-origin POST /api/scan-include
	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7890/api/scan-include", bytes.NewBufferString(`{"path":"/opt/x"}`))
	req.Host = "127.0.0.1:7890"
	req.Header.Set("Origin", "http://evil.example")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-origin POST /api/scan-include, got %d", rec.Code)
	}

	// Auth check in LAN mode blocks unauthenticated GET/POST /api/scan-include
	lanHandler, _, _, _, _ := setupTestServerEnv(t, true)
	req = httptest.NewRequest(http.MethodGet, "/api/scan-include", nil)
	rec = httptest.NewRecorder()
	lanHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated LAN GET /api/scan-include, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/scan-include", bytes.NewBufferString(`{"path":"/opt/x"}`))
	rec = httptest.NewRecorder()
	lanHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated LAN POST /api/scan-include, got %d", rec.Code)
	}
}

func TestBuildGrowthDirsSkipsPrivateTmpRootOnly(t *testing.T) {
	home := "/Users/tester"
	dirs := []scanner.DirEntry{
		{Path: "/private/tmp", Phys: 5 << 30, Files: 100, MTime: 1700000000, Depth: 2},
		{Path: "/private/tmp/build-cache", Phys: 2 << 30, Files: 50, MTime: 1700000000, Depth: 3},
	}
	deltas := map[string]int64{
		"/private/tmp":             1 << 30,
		"/private/tmp/build-cache": 512 << 20,
	}
	got := buildGrowthDirs(home, dirs, deltas, 10)
	if len(got) != 1 {
		t.Fatalf("expected exactly 1 growth dir (skipping /private/tmp root), got %d: %+v", len(got), got)
	}
	if got[0].Path != "/private/tmp/build-cache" {
		t.Fatalf("expected /private/tmp/build-cache to be retained, got %q", got[0].Path)
	}
}

func TestSingleFileReviewItemInItemsAndPlan(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	cfgPath := filepath.Join(tmp, "config.yaml")
	dataDir := filepath.Join(tmp, "data")

	downloadsDir := filepath.Join(home, "Downloads")
	if err := os.MkdirAll(downloadsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	hugeFile := filepath.Join(downloadsDir, "ubuntu-24.04.iso")
	if err := os.WriteFile(hugeFile, []byte("iso-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(cfgPath, config.DefaultConfig()); err != nil {
		t.Fatal(err)
	}

	snap := &snapshot.Snapshot{
		ID:        "2026-12-06T14-00-00",
		CreatedAt: "2026-12-06T14:00:00+08:00",
		System: macos.SystemContext{
			Hostname: "test-mac",
			HomeDir:  home,
			RootDisk: macos.DiskUsage{Path: "/", FSType: "apfs", TotalBytes: 500 << 30, UsedBytes: 310 << 30, FreeBytes: 190 << 30, UsedPct: 62},
		},
		Scan: scanner.ScanResult{
			TotalPhys: 3 << 30,
			Dirs: []scanner.DirEntry{
				{Path: downloadsDir, Phys: 3 << 30, Files: 1, MTime: 1700001000},
			},
			LargeFiles: []scanner.FileEntry{
				{Path: hugeFile, Phys: 3 << 30, MTime: 1700001000},
			},
		},
	}
	if _, err := snapshot.Save(dataDir, snap, 20); err != nil {
		t.Fatal(err)
	}
	if err := dossier.SaveFindings(dataDir, []dossier.Finding{
		{
			Path:              "~/Downloads/ubuntu-24.04.iso",
			Title:             "Ubuntu 安装镜像",
			Category:          "downloads",
			Risk:              "safe",
			ReDownloadCost:    "low",
			ActionMode:        "trash",
			RecommendedAction: "trash",
			Explain:           "已下载的系统 ISO 镜像，可按需移入废纸篓。",
		},
	}); err != nil {
		t.Fatal(err)
	}

	h, _, err := NewHandler(Options{
		ConfigPath: cfgPath,
		DataDir:    dataDir,
		HomeDir:    home,
		LAN:        false,
	})
	if err != nil {
		t.Fatalf("NewHandler failed: %v", err)
	}

	// GET /api/items returns the single-file ReviewItem
	req := httptest.NewRequest(http.MethodGet, "/api/items", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/items failed: %d %s", rec.Code, rec.Body.String())
	}
	var itemsResp ItemsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &itemsResp); err != nil {
		t.Fatalf("decode /api/items: %v", err)
	}
	var fileItem *ItemDTO
	for i := range itemsResp.Items {
		if itemsResp.Items[i].DisplayPath == "~/Downloads/ubuntu-24.04.iso" {
			fileItem = &itemsResp.Items[i]
			break
		}
	}
	if fileItem == nil {
		t.Fatalf("expected single-file ReviewItem for ~/Downloads/ubuntu-24.04.iso in /api/items, got %+v", itemsResp.Items)
	}
	if fileItem.Files != 1 || !fileItem.ExistsOnDisk || fileItem.Handled {
		t.Fatalf("unexpected single-file item metadata: files=%d exists=%v handled=%v", fileItem.Files, fileItem.ExistsOnDisk, fileItem.Handled)
	}

	// POST /api/plan accepts the single-file ReviewItem
	pl := plan.Plan{
		Version:    1,
		SnapshotID: snap.ID,
		Items: []plan.PlanEntry{
			{
				ID:          fileItem.ID,
				Source:      fileItem.Source,
				Title:       fileItem.Title,
				Action:      plan.ActionTrash,
				ActionMode:  fileItem.ActionMode,
				Risk:        fileItem.Risk,
				DisplayPath: fileItem.DisplayPath,
				Paths:       fileItem.Paths,
				PhysBytes:   fileItem.PhysBytes,
			},
		},
	}
	rawPlan, _ := json.Marshal(pl)
	req = httptest.NewRequest(http.MethodPost, "/api/plan", bytes.NewReader(rawPlan))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/plan failed for single-file item: %d %s", rec.Code, rec.Body.String())
	}

	// After removing the file and recording completion history, /api/items marks it handled
	if err := os.Remove(hugeFile); err != nil {
		t.Fatal(err)
	}
	if err := plan.AppendHistory(dataDir, []plan.HistoryEntry{{
		ID:          fileItem.ID,
		Title:       fileItem.Title,
		Action:      plan.ActionTrash,
		DisplayPath: fileItem.DisplayPath,
		Paths:       fileItem.Paths,
		PhysBytes:   fileItem.PhysBytes,
		ExecutedAt:  "2026-12-06T14:05:00+08:00",
		Status:      plan.HistoryCompleted,
	}}); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/items", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/items after delete failed: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &itemsResp); err != nil {
		t.Fatalf("decode /api/items after delete: %v", err)
	}
	fileItem = nil
	for i := range itemsResp.Items {
		if itemsResp.Items[i].DisplayPath == "~/Downloads/ubuntu-24.04.iso" {
			fileItem = &itemsResp.Items[i]
			break
		}
	}
	if fileItem == nil {
		t.Fatalf("single-file ReviewItem missing after delete")
	}
	if fileItem.ExistsOnDisk || !fileItem.Handled {
		t.Fatalf("expected single-file item to be handled after removal: exists=%v handled=%v", fileItem.ExistsOnDisk, fileItem.Handled)
	}
}
