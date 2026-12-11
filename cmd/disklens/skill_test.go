package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/northsea4/disklens/skills"
)

func TestSkillCheckMatchedAndMismatched(t *testing.T) {
	home := t.TempDir()
	matchPath := filepath.Join(home, "SKILL.md")
	if err := os.WriteFile(matchPath, skills.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	mismatchPath := filepath.Join(home, "SKILL-old.md")
	oldContent := append(skills.Bytes(), []byte("\n# outdated\n")...)
	if err := os.WriteFile(mismatchPath, oldContent, 0o644); err != nil {
		t.Fatal(err)
	}

	origVer, origCommit, origDate := version, commit, date
	defer func() {
		version, commit, date = origVer, origCommit, origDate
	}()
	version = "v0.2.0"
	commit = "abc1234"
	date = "2026-12-11T00:00:00Z"

	// 1. Human mode: matched
	t.Run("human_matched", func(t *testing.T) {
		root := newRootCmd(home)
		var out, errBuf bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&errBuf)
		root.SetArgs([]string{"skill", "check", matchPath})
		if err := root.Execute(); err != nil {
			t.Fatalf("expected match to succeed, got error: %v", err)
		}
		got := out.String()
		for _, want := range []string{"一致", "v0.2.0", skills.ShortSHA256()} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected output to contain %q, got:\n%s", want, got)
			}
		}
	})

	// 2. Human mode: mismatched
	t.Run("human_mismatched", func(t *testing.T) {
		root := newRootCmd(home)
		var out, errBuf bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&errBuf)
		root.SetArgs([]string{"skill", "check", mismatchPath})
		err := root.Execute()
		if err == nil {
			t.Fatal("expected mismatch to return non-nil error")
		}
		got := out.String()
		for _, want := range []string{
			"不一致",
			"v0.2.0",
			mismatchPath,
			skills.ShortSHA256(),
			skills.ShortHash(skills.HashBytes(oldContent)),
			"disklens skill print",
		} {
			if !strings.Contains(got, want) {
				t.Fatalf("expected mismatch output to contain %q, got:\n%s", want, got)
			}
		}
		if strings.Contains(errBuf.String(), "用法:") {
			t.Fatalf("did not expect usage output on mismatch, got stderr:\n%s", errBuf.String())
		}
	})

	// 3. JSON mode: matched
	t.Run("json_matched", func(t *testing.T) {
		root := newRootCmd(home)
		var out, errBuf bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&errBuf)
		root.SetArgs([]string{"skill", "check", "--json", matchPath})
		if err := root.Execute(); err != nil {
			t.Fatalf("expected --json match to succeed, got: %v", err)
		}
		var res skillCheckResult
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("invalid JSON output: %v\nraw:\n%s", err, out.String())
		}
		if !res.Matched {
			t.Fatalf("expected matched=true, got %+v", res)
		}
		if res.CLIVersion != "v0.2.0" || res.CLICommit != "abc1234" {
			t.Fatalf("unexpected cli metadata: %+v", res)
		}
		if res.Path != matchPath {
			t.Fatalf("unexpected path: got %q, want %q", res.Path, matchPath)
		}
		if res.ExpectedSHA256 != skills.SHA256() || res.ExpectedShortSHA != skills.ShortSHA256() {
			t.Fatalf("unexpected expected sha: %+v", res)
		}
		if res.ActualSHA256 != skills.SHA256() || res.ActualShortSHA != skills.ShortSHA256() {
			t.Fatalf("unexpected actual sha: %+v", res)
		}
		if res.Hint != "" {
			t.Fatalf("expected empty hint on match, got %q", res.Hint)
		}
	})

	// 4. JSON mode: mismatched
	t.Run("json_mismatched", func(t *testing.T) {
		root := newRootCmd(home)
		var out, errBuf bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&errBuf)
		root.SetArgs([]string{"skill", "check", "--json", mismatchPath})
		err := root.Execute()
		if err == nil {
			t.Fatal("expected --json mismatch to return non-nil error")
		}
		var res skillCheckResult
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("stdout must remain valid JSON on mismatch: %v\nraw:\n%s", err, out.String())
		}
		if res.Matched {
			t.Fatalf("expected matched=false, got %+v", res)
		}
		if res.ActualSHA256 != skills.HashBytes(oldContent) {
			t.Fatalf("unexpected actual_sha256: got %q, want %q", res.ActualSHA256, skills.HashBytes(oldContent))
		}
		if res.Hint == "" || !strings.Contains(res.Hint, "disklens skill print") {
			t.Fatalf("expected actionable hint on mismatch, got %q", res.Hint)
		}
	})

	// 5. Missing file
	t.Run("missing_file", func(t *testing.T) {
		root := newRootCmd(home)
		var out, errBuf bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&errBuf)
		root.SetArgs([]string{"skill", "check", filepath.Join(home, "nonexistent.md")})
		err := root.Execute()
		if err == nil {
			t.Fatal("expected error for missing file")
		}
		if !strings.Contains(err.Error(), "不存在") {
			t.Fatalf("expected Chinese not-exist error, got: %v", err)
		}
	})

	// 6. Directory path
	t.Run("directory_path", func(t *testing.T) {
		root := newRootCmd(home)
		var out, errBuf bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&errBuf)
		root.SetArgs([]string{"skill", "check", home})
		err := root.Execute()
		if err == nil {
			t.Fatal("expected error for directory path")
		}
		if !strings.Contains(err.Error(), "目录") {
			t.Fatalf("expected Chinese directory error, got: %v", err)
		}
	})

	// 7. Tilde expansion
	t.Run("tilde_expansion", func(t *testing.T) {
		root := newRootCmd(home)
		var out, errBuf bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&errBuf)
		root.SetArgs([]string{"skill", "check", "--json", "~/SKILL.md"})
		if err := root.Execute(); err != nil {
			t.Fatalf("expected ~/SKILL.md to expand and match, got: %v", err)
		}
		var res skillCheckResult
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("invalid JSON: %v", err)
		}
		if !res.Matched || res.Path != matchPath {
			t.Fatalf("unexpected tilde result: %+v", res)
		}
	})

	// 8. Symlink pointing to regular file
	t.Run("symlink_to_regular_file", func(t *testing.T) {
		linkPath := filepath.Join(home, "SKILL-link.md")
		if err := os.Symlink(matchPath, linkPath); err != nil {
			t.Fatalf("create symlink: %v", err)
		}
		root := newRootCmd(home)
		var out, errBuf bytes.Buffer
		root.SetOut(&out)
		root.SetErr(&errBuf)
		root.SetArgs([]string{"skill", "check", linkPath})
		if err := root.Execute(); err != nil {
			t.Fatalf("expected symlink to regular file to succeed, got: %v", err)
		}
	})
}

func TestSkillPrintExactBytes(t *testing.T) {
	home := t.TempDir()
	root := newRootCmd(home)
	var out, errBuf bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errBuf)
	root.SetArgs([]string{"skill", "print"})
	if err := root.Execute(); err != nil {
		t.Fatalf("skill print failed: %v", err)
	}

	if errBuf.Len() != 0 {
		t.Fatalf("expected empty stderr from skill print, got %q", errBuf.String())
	}
	if !bytes.Equal(out.Bytes(), skills.Bytes()) {
		t.Fatalf("skill print output differs from skills.Bytes() (got %d bytes, want %d bytes)", out.Len(), len(skills.Bytes()))
	}

	diskBytes, err := os.ReadFile(filepath.Join("..", "..", "skills", "disklens", "SKILL.md"))
	if err != nil {
		t.Fatalf("read source SKILL.md: %v", err)
	}
	if !bytes.Equal(out.Bytes(), diskBytes) {
		t.Fatalf("skill print output differs from source skills/disklens/SKILL.md (got %d bytes, want %d bytes)", out.Len(), len(diskBytes))
	}
}
