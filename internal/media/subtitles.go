package media

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// DiscoveredSubtitle represents a matched subtitle file for a video.
type DiscoveredSubtitle struct {
	FilePath  string
	Format    string // "vtt" or "srt"
	LangCode  string
	Label     string
	IsDefault bool
}

var srtTimeArrowRe = regexp.MustCompile(`^(\d{1,2}:\d{2}:\d{2}),(\d{3})(\s*-->\s*)(\d{1,2}:\d{2}:\d{2}),(\d{3})(.*)$`)

// windows1254High maps bytes 0x80..0xFF for Windows-1254 (Turkish) fallback decoding.
var windows1254High = [128]rune{
	0x20AC, 0xFFFD, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021,
	0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0xFFFD, 0xFFFD, 0xFFFD,
	0xFFFD, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014,
	0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0xFFFD, 0xFFFD, 0x0178,
	0x00A0, 0x00A1, 0x00A2, 0x00A3, 0x00A4, 0x00A5, 0x00A6, 0x00A7,
	0x00A8, 0x00A9, 0x00AA, 0x00AB, 0x00AC, 0x00AD, 0x00AE, 0x00AF,
	0x00B0, 0x00B1, 0x00B2, 0x00B3, 0x00B4, 0x00B5, 0x00B6, 0x00B7,
	0x00B8, 0x00B9, 0x00BA, 0x00BB, 0x00BC, 0x00BD, 0x00BE, 0x00BF,
	0x00C0, 0x00C1, 0x00C2, 0x00C3, 0x00C4, 0x00C5, 0x00C6, 0x00C7,
	0x00C8, 0x00C9, 0x00CA, 0x00CB, 0x00CC, 0x00CD, 0x00CE, 0x00CF,
	0x011E, 0x00D1, 0x00D2, 0x00D3, 0x00D4, 0x00D5, 0x00D6, 0x00D7,
	0x00D8, 0x00D9, 0x00DA, 0x00DB, 0x00DC, 0x0130, 0x015E, 0x00DF,
	0x00E0, 0x00E1, 0x00E2, 0x00E3, 0x00E4, 0x00E5, 0x00E6, 0x00E7,
	0x00E8, 0x00E9, 0x00EA, 0x00EB, 0x00EC, 0x00ED, 0x00EE, 0x00EF,
	0x011F, 0x00F1, 0x00F2, 0x00F3, 0x00F4, 0x00F5, 0x00F6, 0x00F7,
	0x00F8, 0x00F9, 0x00FA, 0x00FB, 0x00FC, 0x0131, 0x015F, 0x00FF,
}

func decodeSubtitleBytes(raw []byte) string {
	// Strip UTF-8 BOM if present.
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if utf8.Valid(raw) {
		return string(raw)
	}
	// Fallback to Windows-1254 (Turkish / Western European compatible).
	var b strings.Builder
	b.Grow(len(raw))
	for _, c := range raw {
		if c < 0x80 {
			b.WriteByte(c)
		} else {
			b.WriteRune(windows1254High[c-0x80])
		}
	}
	return b.String()
}

// SRTToVTT converts SubRip (.srt) bytes to browser-native WebVTT (.vtt).
func SRTToVTT(raw []byte) string {
	text := decodeSubtitleBytes(raw)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	lines := strings.Split(text, "\n")
	var out strings.Builder
	out.Grow(len(text) + 16)
	out.WriteString("WEBVTT\n\n")

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if m := srtTimeArrowRe.FindStringSubmatch(trimmed); m != nil {
			start := normalizeVTTTime(m[1]) + "." + m[2]
			end := normalizeVTTTime(m[4]) + "." + m[5]
			out.WriteString(start + " --> " + end + m[6] + "\n")
			continue
		}
		out.WriteString(line)
		out.WriteByte('\n')
	}
	return out.String()
}

func normalizeVTTTime(hms string) string {
	parts := strings.Split(hms, ":")
	if len(parts) == 3 && len(parts[0]) == 1 {
		return "0" + hms
	}
	return hms
}

// ReadSubtitleAsVTT reads a .vtt or .srt file from disk and returns valid WebVTT text.
func ReadSubtitleAsVTT(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".srt" {
		return SRTToVTT(raw), nil
	}
	text := decodeSubtitleBytes(raw)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	trimmed := strings.TrimLeft(text, " \t\n")
	if !strings.HasPrefix(trimmed, "WEBVTT") {
		return "WEBVTT\n\n" + text, nil
	}
	return text, nil
}

// PairSubtitles pairs candidate subtitle files in a directory with a given video filename.
// Automatically prefers .vtt when an identical-stem .srt also exists.
func PairSubtitles(videoFilename string, dirSubtitlePaths []string) []DiscoveredSubtitle {
	videoStem := strings.TrimSuffix(videoFilename, filepath.Ext(videoFilename))
	videoStemLower := strings.ToLower(videoStem)

	type candidate struct {
		sub DiscoveredSubtitle
		key string // normalized suffix/lang key for dedup
	}

	var matched []candidate
	for _, sp := range dirSubtitlePaths {
		base := filepath.Base(sp)
		ext := strings.ToLower(filepath.Ext(base))
		if ext != ".vtt" && ext != ".srt" {
			continue
		}
		stem := strings.TrimSuffix(base, filepath.Ext(base))
		stemLower := strings.ToLower(stem)

		var suffix string
		if stemLower == videoStemLower {
			suffix = ""
		} else if strings.HasPrefix(stemLower, videoStemLower) {
			rest := stem[len(videoStem):]
			if len(rest) == 0 {
				continue
			}
			// Must be separated by '.', '_', '-', ' ', or '('
			first := rest[0]
			if first != '.' && first != '_' && first != '-' && first != ' ' && first != '(' {
				continue
			}
			suffix = strings.Trim(rest, "._- ()[]")
		} else {
			continue
		}

		lang, label := inferSubtitleLang(suffix)
		key := strings.ToLower(suffix)
		matched = append(matched, candidate{
			sub: DiscoveredSubtitle{
				FilePath: sp,
				Format:   strings.TrimPrefix(ext, "."),
				LangCode: lang,
				Label:    label,
			},
			key: key,
		})
	}

	// Deduplicate identical-stem (.vtt preferred over .srt).
	byKey := make(map[string]DiscoveredSubtitle)
	for _, c := range matched {
		if existing, ok := byKey[c.key]; ok {
			if existing.Format == "srt" && c.sub.Format == "vtt" {
				byKey[c.key] = c.sub
			}
			continue
		}
		byKey[c.key] = c.sub
	}

	var out []DiscoveredSubtitle
	for _, s := range byKey {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		// Default (English or empty suffix) first, then alphabetical label.
		if out[i].LangCode == "en" && out[j].LangCode != "en" {
			return true
		}
		if out[j].LangCode == "en" && out[i].LangCode != "en" {
			return false
		}
		return strings.ToLower(out[i].Label) < strings.ToLower(out[j].Label)
	})
	if len(out) > 0 {
		out[0].IsDefault = true
	}
	return out
}

func inferSubtitleLang(suffix string) (code, label string) {
	s := strings.ToLower(strings.TrimSpace(suffix))
	if s == "" {
		return "en", "Subtitles"
	}
	switch {
	case s == "en" || s == "eng" || strings.Contains(s, "english"):
		return "en", "English"
	case s == "tr" || s == "tur" || strings.Contains(s, "turkish") || strings.Contains(s, "türkçe"):
		return "tr", "Turkish"
	case s == "ar" || s == "ara" || strings.Contains(s, "arabic"):
		return "ar", "Arabic"
	case s == "es" || s == "spa" || strings.Contains(s, "spanish"):
		return "es", "Spanish"
	case s == "fr" || s == "fre" || strings.Contains(s, "french"):
		return "fr", "French"
	case s == "de" || s == "ger" || strings.Contains(s, "german"):
		return "de", "German"
	case s == "ur" || s == "urd" || strings.Contains(s, "urdu"):
		return "ur", "Urdu"
	default:
		if len(s) <= 3 {
			return s, strings.ToUpper(s)
		}
		return "und", suffix
	}
}
