package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	MatchExact  = "exact"
	MatchGlob   = "glob"
	MatchRuleID = "rule_id"
)

type IgnoreRule struct {
	Match        string  `yaml:"match" json:"match"`
	Type         string  `yaml:"type" json:"type"` // exact | glob | rule_id
	Reason       string  `yaml:"reason,omitempty" json:"reason,omitempty"`
	WarnAboveGB  float64 `yaml:"warn_above_gb,omitempty" json:"warn_above_gb,omitempty"`
	WarnGrowthGB float64 `yaml:"warn_growth_gb,omitempty" json:"warn_growth_gb,omitempty"`
	CreatedAt    string  `yaml:"created_at,omitempty" json:"created_at,omitempty"`
}

type Config struct {
	Version      int            `yaml:"version" json:"version"`
	BackupRoot   string         `yaml:"backup_root,omitempty" json:"backup_root,omitempty"`
	MaxSnapshots int            `yaml:"max_snapshots,omitempty" json:"max_snapshots,omitempty"`
	ProjectRoots []string       `yaml:"project_roots,omitempty" json:"project_roots,omitempty"`
	Ignore       []IgnoreRule   `yaml:"ignore,omitempty" json:"ignore,omitempty"`
	ScanExclude  []string       `yaml:"scan_exclude,omitempty" json:"scan_exclude,omitempty"`
	ScanInclude  []string       `yaml:"scan_include,omitempty" json:"scan_include,omitempty"`
	Extra        map[string]any `yaml:",inline" json:"-"`
}

func DefaultConfigPath(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".config", "disklens", "config.yaml")
}

func DefaultDataDir(home string) string {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	return filepath.Join(home, ".local", "share", "disklens")
}

func DefaultConfig() *Config {
	return &Config{
		Version:      1,
		MaxSnapshots: 20,
		ProjectRoots: []string{"~/dev", "~/Projects", "~/Code", "~/workspace"},
		ScanExclude: []string{
			"~/OrbStack",
			"~/Library/CloudStorage",
			"~/Library/Mobile Documents",
		},
	}
}

// Load reads config from path. If file does not exist, returns DefaultConfig().
// If file exists but fails to parse, returns an explicit error (NEVER silently overwrites).
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultConfig(), nil
		}
		return nil, fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}
	cfg := DefaultConfig()
	if err := yaml.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("解析配置文件 %s 失败（请手动修复，拒绝自动覆盖）: %w", path, err)
	}
	if cfg.Version == 0 {
		cfg.Version = 1
	}
	if cfg.MaxSnapshots <= 0 {
		cfg.MaxSnapshots = 20
	}
	return cfg, nil
}

// Save writes config atomically to path.
func Save(path string, cfg *Config) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	out, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".config.yaml.tmp-*")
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
	if _, err := tmp.Write(out); err != nil {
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
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// AddIgnore appends or updates an ignore rule cleanly.
func (c *Config) AddIgnore(rule IgnoreRule) error {
	switch rule.Type {
	case "":
		if strings.ContainsAny(rule.Match, "*?[") {
			rule.Type = MatchGlob
		} else {
			rule.Type = MatchExact
		}
	case MatchExact, MatchGlob, MatchRuleID:
	default:
		return fmt.Errorf("无效的忽略类型 %q：必须为 %s、%s 或 %s", rule.Type, MatchExact, MatchGlob, MatchRuleID)
	}
	if strings.TrimSpace(rule.Match) == "" {
		return fmt.Errorf("忽略规则的匹配模式不能为空")
	}
	if rule.WarnAboveGB < 0 || rule.WarnGrowthGB < 0 {
		return fmt.Errorf("膨胀唤醒阈值不能为负数")
	}
	if rule.CreatedAt == "" {
		rule.CreatedAt = time.Now().Format("2006-01-02")
	}
	for i := range c.Ignore {
		if c.Ignore[i].Match == rule.Match && c.Ignore[i].Type == rule.Type {
			c.Ignore[i] = rule
			return nil
		}
	}
	c.Ignore = append(c.Ignore, rule)
	return nil
}

// RemoveIgnore removes matching ignore rules and returns true if any were removed.
func (c *Config) RemoveIgnore(match string) bool {
	kept := c.Ignore[:0]
	removed := false
	for _, r := range c.Ignore {
		if r.Match == match {
			removed = true
			continue
		}
		kept = append(kept, r)
	}
	c.Ignore = kept
	return removed
}

// AddScanExclude appends a scan-exclude path if not already present.
func (c *Config) AddScanExclude(p string) error {
	p = strings.TrimSpace(p)
	if p == "" {
		return fmt.Errorf("扫描跳过路径（scan_exclude）不能为空")
	}
	for _, existing := range c.ScanExclude {
		if existing == p {
			return nil
		}
	}
	c.ScanExclude = append(c.ScanExclude, p)
	return nil
}

// RemoveScanExclude removes a scan-exclude path and returns true if found.
func (c *Config) RemoveScanExclude(p string) bool {
	kept := c.ScanExclude[:0]
	removed := false
	for _, existing := range c.ScanExclude {
		if existing == p {
			removed = true
			continue
		}
		kept = append(kept, existing)
	}
	c.ScanExclude = kept
	return removed
}

// AddScanInclude appends a scan-include path if not already present.
func (c *Config) AddScanInclude(p string) error {
	p = strings.TrimSpace(p)
	if p == "" {
		return fmt.Errorf("扫描补充路径（scan_include）不能为空")
	}
	for _, existing := range c.ScanInclude {
		if existing == p {
			return nil
		}
	}
	c.ScanInclude = append(c.ScanInclude, p)
	return nil
}

// RemoveScanInclude removes a scan-include path and returns true if found.
func (c *Config) RemoveScanInclude(p string) bool {
	kept := c.ScanInclude[:0]
	removed := false
	for _, existing := range c.ScanInclude {
		if existing == p {
			removed = true
			continue
		}
		kept = append(kept, existing)
	}
	c.ScanInclude = kept
	return removed
}

// MatchIgnore checks whether an item (path + ruleID) is ignored, and whether a bloat
// watchdog threshold (warn_above_gb or warn_growth_gb) was triggered to wake it up.
func (c *Config) MatchIgnore(home, itemPath, ruleID string, physBytes uint64, deltaBytes int64) (matched *IgnoreRule, wakeReason string) {
	normItem := normalizePath(home, itemPath)
	for i := range c.Ignore {
		r := &c.Ignore[i]
		hit := false
		switch r.Type {
		case MatchRuleID:
			hit = ruleID != "" && r.Match == ruleID
		case MatchGlob:
			pat := normalizePath(home, r.Match)
			hit = matchGlob(pat, normItem)
		default: // exact
			target := normalizePath(home, r.Match)
			hit = normItem == target || strings.HasPrefix(normItem, target+"/")
		}
		if !hit {
			continue
		}
		physGB := float64(physBytes) / (1024 * 1024 * 1024)
		growthGB := float64(deltaBytes) / (1024 * 1024 * 1024)
		var reasons []string
		if r.WarnAboveGB > 0 && physGB >= r.WarnAboveGB {
			reasons = append(reasons, fmt.Sprintf("体积已达 %.2f GiB（超过阈值 %.1f GiB）", physGB, r.WarnAboveGB))
		}
		if r.WarnGrowthGB > 0 && growthGB >= r.WarnGrowthGB {
			reasons = append(reasons, fmt.Sprintf("较上次快照暴涨 +%.2f GiB（超过阈值 %.1f GiB）", growthGB, r.WarnGrowthGB))
		}
		return r, strings.Join(reasons, "；")
	}
	return nil, ""
}

func normalizePath(home, p string) string {
	if p == "~" {
		return filepath.Clean(home)
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Clean(filepath.Join(home, p[2:]))
	}
	return filepath.Clean(p)
}

// matchGlob supports standard filepath.Match plus "**" recursive wildcards.
func matchGlob(pattern, path string) bool {
	if !strings.Contains(pattern, "**") {
		ok, _ := filepath.Match(pattern, path)
		return ok
	}
	parts := strings.Split(pattern, "**")
	if len(parts) == 2 {
		prefix := strings.TrimSuffix(parts[0], "/")
		suffix := strings.TrimPrefix(parts[1], "/")
		if prefix != "" {
			if prefix == "/" {
				if !strings.HasPrefix(path, "/") {
					return false
				}
			} else if path != prefix && !strings.HasPrefix(path, prefix+"/") {
				return false
			}
		}
		if suffix == "" {
			return true
		}
		rest := strings.TrimPrefix(strings.TrimPrefix(path, prefix), "/")
		segs := strings.Split(rest, "/")
		for i := range segs {
			cand := strings.Join(segs[i:], "/")
			if ok, _ := filepath.Match(suffix, cand); ok {
				return true
			}
		}
		return false
	}
	ok, _ := filepath.Match(pattern, path)
	return ok
}
