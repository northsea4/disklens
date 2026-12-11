package macos

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation
#include <stdlib.h>
#include "native_darwin.h"
*/
import "C"

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

type DiskUsage struct {
	Path       string  `json:"path"`
	FSType     string  `json:"fs_type"`
	TotalBytes uint64  `json:"total_bytes"`
	UsedBytes  uint64  `json:"used_bytes"`
	FreeBytes  uint64  `json:"free_bytes"`
	UsedPct    float64 `json:"used_pct"`
}

type FDAStatus struct {
	Granted    bool     `json:"granted"`
	Checked    []string `json:"checked"`
	Denied     []string `json:"denied"`
}

type InstalledApp struct {
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	BundleID    string `json:"bundle_id"`
	Path        string `json:"path"`
}

type SystemContext struct {
	CollectedAt     string            `json:"collected_at"`
	Hostname        string            `json:"hostname"`
	HomeDir         string            `json:"home_dir"`
	RootDisk        DiskUsage         `json:"root_disk"`
	ExternalVolumes []DiskUsage       `json:"external_volumes"`
	FDA             FDAStatus         `json:"fda"`
	APFSSnapshots   []string          `json:"apfs_snapshots"`
	InstalledApps   []InstalledApp    `json:"installed_apps"`
	ContainerNames  map[string]string `json:"container_names"`
	RunningApps     []string          `json:"running_apps"`
}

// TrashItem safely moves path to the macOS Trash using NSFileManager.
// Preserves Finder "Put Back" support and does not follow symlinks.
func TrashItem(path string) error {
	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))

	var errBuf [512]C.char
	rc := C.dl_trash_item(cPath, &errBuf[0], C.int(len(errBuf)))
	if rc != 0 {
		return fmt.Errorf("trash %s: %s", path, C.GoString(&errBuf[0]))
	}
	return nil
}

// DisplayName returns the Finder localized display name for path.
func DisplayName(path string) string {
	cPath := C.CString(path)
	defer C.free(unsafe.Pointer(cPath))
	res := C.dl_display_name(cPath)
	if res == nil {
		return filepath.Base(path)
	}
	defer C.free(unsafe.Pointer(res))
	return C.GoString(res)
}

// GetDiskUsage queries filesystem capacity and type via statfs.
func GetDiskUsage(path string) (DiskUsage, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return DiskUsage{}, err
	}
	bsize := uint64(st.Bsize)
	total := st.Blocks * bsize
	free := st.Bavail * bsize
	used := uint64(0)
	if total > free {
		used = total - free
	}
	pct := 0.0
	if total > 0 {
		pct = float64(used) / float64(total) * 100.0
	}
	fsType := cInt8ArrayToString(st.Fstypename[:])
	return DiskUsage{
		Path:       path,
		FSType:     fsType,
		TotalBytes: total,
		UsedBytes:  used,
		FreeBytes:  free,
		UsedPct:    float64(int(pct*10+0.5)) / 10.0,
	}, nil
}

func cInt8ArrayToString(arr []int8) string {
	b := make([]byte, 0, len(arr))
	for _, v := range arr {
		if v == 0 {
			break
		}
		b = append(b, byte(v))
	}
	return string(b)
}

// ListExternalVolumes returns mounted external volumes under /Volumes.
func ListExternalVolumes() []DiskUsage {
	entries, err := os.ReadDir("/Volumes")
	if err != nil {
		return nil
	}
	var vols []DiskUsage
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || name == "com.apple.TimeMachine.localsnapshots" {
			continue
		}
		full := filepath.Join("/Volumes", name)
		fi, err := os.Lstat(full)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			continue
		}
		if du, err := GetDiskUsage(full); err == nil && du.TotalBytes > 0 {
			vols = append(vols, du)
		}
	}
	return vols
}

// CheckFDA probes macOS TCC-protected directories to detect Full Disk Access.
func CheckFDA(home string) FDAStatus {
	probes := []string{
		filepath.Join(home, "Library/Safari"),
		filepath.Join(home, "Library/Messages"),
		filepath.Join(home, "Library/Mail"),
	}
	st := FDAStatus{Granted: true}
	for _, p := range probes {
		if _, err := os.Stat(p); os.IsNotExist(err) {
			continue
		}
		st.Checked = append(st.Checked, p)
		if _, err := os.ReadDir(p); err != nil {
			st.Granted = false
			st.Denied = append(st.Denied, p)
		}
	}
	return st
}

// ListAPFSSnapshots checks local Time Machine APFS snapshots.
func ListAPFSSnapshots() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmutil", "listlocalsnapshots", "/").Output()
	if err != nil {
		return nil
	}
	var snaps []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "com.apple.") {
			snaps = append(snaps, line)
		}
	}
	return snaps
}

// IndexInstalledApps indexes .app bundles in /Applications and ~/Applications.
func IndexInstalledApps(home string) []InstalledApp {
	roots := []string{"/Applications", filepath.Join(home, "Applications")}
	seen := make(map[string]bool)
	var apps []InstalledApp

	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		candidates := make([]string, 0, len(entries))
		for _, e := range entries {
			full := filepath.Join(root, e.Name())
			if strings.HasSuffix(e.Name(), ".app") {
				candidates = append(candidates, full)
			} else if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				if subs, err := os.ReadDir(full); err == nil {
					for _, se := range subs {
						if strings.HasSuffix(se.Name(), ".app") {
							candidates = append(candidates, filepath.Join(full, se.Name()))
						}
					}
				}
			}
		}
		for _, appPath := range candidates {
			if seen[appPath] {
				continue
			}
			seen[appPath] = true
			plistPath := filepath.Join(appPath, "Contents", "Info.plist")
			bid, dname := readAppPlist(plistPath)
			if dname == "" {
				dname = DisplayName(appPath)
			}
			apps = append(apps, InstalledApp{
				Name:        strings.TrimSuffix(filepath.Base(appPath), ".app"),
				DisplayName: dname,
				BundleID:    bid,
				Path:        appPath,
			})
		}
	}
	sort.Slice(apps, func(i, j int) bool { return apps[i].Name < apps[j].Name })
	return apps
}

func readAppPlist(plistPath string) (string, string) {
	cPath := C.CString(plistPath)
	defer C.free(unsafe.Pointer(cPath))
	var cBid, cName *C.char
	if C.dl_read_app_plist(cPath, &cBid, &cName) != 0 {
		return "", ""
	}
	var bid, name string
	if cBid != nil {
		bid = C.GoString(cBid)
		C.free(unsafe.Pointer(cBid))
	}
	if cName != nil {
		name = C.GoString(cName)
		C.free(unsafe.Pointer(cName))
	}
	return bid, name
}

// MapContainerDisplayNames maps ~/Library/Containers/<dir> to its localized Finder name.
func MapContainerDisplayNames(home string) map[string]string {
	res := make(map[string]string)
	cdir := filepath.Join(home, "Library/Containers")
	entries, err := os.ReadDir(cdir)
	if err != nil {
		return res
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		disp := DisplayName(filepath.Join(cdir, name))
		if disp != "" && disp != name {
			res[name] = disp
		}
	}
	return res
}

// DetectRunningApps returns a normalized list of notable active processes for lock warnings.
func DetectRunningApps() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-axo", "comm").Output()
	if err != nil {
		return nil
	}
	keywords := map[string]string{
		"google chrome":      "Google Chrome",
		"visual studio code": "Visual Studio Code",
		"code helper":        "Visual Studio Code",
		"webstorm":           "WebStorm",
		"phpstorm":           "PhpStorm",
		"android studio":     "Android Studio",
		"xcode":              "Xcode",
		"orbstack":           "OrbStack",
		"docker":             "Docker",
		"mysqld":             "MySQL",
		"gradle":             "Gradle",
	}
	found := make(map[string]bool)
	for _, line := range strings.Split(strings.ToLower(string(out)), "\n") {
		for kw, label := range keywords {
			if strings.Contains(line, kw) {
				found[label] = true
			}
		}
	}
	var list []string
	for k := range found {
		list = append(list, k)
	}
	sort.Strings(list)
	return list
}

// CollectLightContext gathers fast macOS system metadata (disk usage, volumes, FDA, running apps)
// without slow app bundle indexing or APFS snapshot enumeration, suitable for targeted scans.
func CollectLightContext(home string) SystemContext {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	host, _ := os.Hostname()
	rootDisk, err := GetDiskUsage("/System/Volumes/Data")
	if err != nil {
		rootDisk, _ = GetDiskUsage("/")
	}
	return SystemContext{
		CollectedAt:     time.Now().Format(time.RFC3339),
		Hostname:        host,
		HomeDir:         home,
		RootDisk:        rootDisk,
		ExternalVolumes: ListExternalVolumes(),
		FDA:             CheckFDA(home),
		RunningApps:     DetectRunningApps(),
	}
}

// CollectContext gathers all macOS system metadata needed for rules & dashboard.
func CollectContext(home string) SystemContext {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	host, _ := os.Hostname()
	rootDisk, err := GetDiskUsage("/System/Volumes/Data")
	if err != nil {
		rootDisk, _ = GetDiskUsage("/")
	}
	return SystemContext{
		CollectedAt:     time.Now().Format(time.RFC3339),
		Hostname:        host,
		HomeDir:         home,
		RootDisk:        rootDisk,
		ExternalVolumes: ListExternalVolumes(),
		FDA:             CheckFDA(home),
		APFSSnapshots:   ListAPFSSnapshots(),
		InstalledApps:   IndexInstalledApps(home),
		ContainerNames:  MapContainerDisplayNames(home),
		RunningApps:     DetectRunningApps(),
	}
}
