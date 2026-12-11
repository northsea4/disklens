package skills

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
)

//go:embed disklens/SKILL.md
var rawSkillMD []byte

var embeddedSHA256 = HashBytes(rawSkillMD)

// Bytes returns a defensive copy of the embedded SKILL.md bytes.
func Bytes() []byte {
	out := make([]byte, len(rawSkillMD))
	copy(out, rawSkillMD)
	return out
}

// Content returns the embedded SKILL.md content as a string.
func Content() string {
	return string(rawSkillMD)
}

// SHA256 returns the 64-character lowercase hex SHA-256 digest of the embedded SKILL.md.
func SHA256() string {
	return embeddedSHA256
}

// ShortSHA256 returns the first 8 characters of SHA256().
func ShortSHA256() string {
	return ShortHash(embeddedSHA256)
}

// HashBytes computes the 64-character lowercase hex SHA-256 digest of data.
func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ShortHash returns the first 8 characters of full, or full as-is if shorter than 8 bytes.
func ShortHash(full string) string {
	if len(full) >= 8 {
		return full[:8]
	}
	return full
}
