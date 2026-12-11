package skills

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestEmbeddedSkillMD(t *testing.T) {
	got := Bytes()
	if len(got) == 0 {
		t.Fatal("expected embedded SKILL.md bytes to be non-empty")
	}

	// Verify byte-for-byte equality with on-disk source file.
	diskBytes, err := os.ReadFile(filepath.Join("disklens", "SKILL.md"))
	if err != nil {
		t.Fatalf("read disklens/SKILL.md: %v", err)
	}
	if !bytes.Equal(got, diskBytes) {
		t.Fatalf("embedded bytes differ from disklens/SKILL.md (embedded=%d bytes, disk=%d bytes)", len(got), len(diskBytes))
	}

	// Verify Content() matches Bytes().
	if Content() != string(diskBytes) {
		t.Fatal("Content() does not match on-disk disklens/SKILL.md")
	}

	// Verify defensive copy isolation.
	origFirst := got[0]
	got[0] ^= 0xff
	again := Bytes()
	if again[0] != origFirst {
		t.Fatalf("mutating returned slice affected embedded bytes: got %#x, want %#x", again[0], origFirst)
	}
}

func TestHashHelpers(t *testing.T) {
	full := SHA256()
	if len(full) != 64 {
		t.Fatalf("expected 64-char SHA256 hex, got len=%d (%q)", len(full), full)
	}
	if want := HashBytes(Bytes()); full != want {
		t.Fatalf("SHA256() = %q, want %q", full, want)
	}

	short := ShortSHA256()
	if len(short) != 8 || short != full[:8] {
		t.Fatalf("ShortSHA256() = %q, want %q", short, full[:8])
	}

	// Known SHA-256 test vector for empty input.
	const emptySHA = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if got := HashBytes(nil); got != emptySHA {
		t.Fatalf("HashBytes(nil) = %q, want %q", got, emptySHA)
	}

	if got := ShortHash(emptySHA); got != "e3b0c442" {
		t.Fatalf("ShortHash(emptySHA) = %q, want %q", got, "e3b0c442")
	}
	if got := ShortHash("12345678"); got != "12345678" {
		t.Fatalf("ShortHash(8 chars) = %q, want %q", got, "12345678")
	}
	if got := ShortHash("abc"); got != "abc" {
		t.Fatalf("ShortHash(short) = %q, want %q", got, "abc")
	}
	if got := ShortHash(""); got != "" {
		t.Fatalf("ShortHash(empty) = %q, want empty", got)
	}
}
