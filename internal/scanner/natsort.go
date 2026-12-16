package scanner

import (
	"path/filepath"
	"strings"
)

// NaturalSortKey transforms numbers in s into zero-padded 10-digit tokens (lowercased)
// so SQLite lexical ORDER BY produces true natural numeric ordering
// (e.g., "2 - Intro" < "10 - Summary").
func NaturalSortKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s) + 16)

	for i := 0; i < len(s); {
		if s[i] >= '0' && s[i] <= '9' {
			j := i
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				j++
			}
			digits := strings.TrimLeft(s[i:j], "0")
			if digits == "" {
				digits = "0"
			}
			if len(digits) < 10 {
				b.WriteString(strings.Repeat("0", 10-len(digits)))
			}
			b.WriteString(digits)
			i = j
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// CleanTitle strips the file extension from a filename for display.
func CleanTitle(filename string) string {
	ext := filepath.Ext(filename)
	t := strings.TrimSpace(strings.TrimSuffix(filename, ext))
	if t == "" {
		return filename
	}
	return t
}
