package media

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSRTToVTTAndTurkishFallback(t *testing.T) {
	// UTF-8 with BOM
	utf8SRT := "\xEF\xBB\xBF1\r\n00:00:01,500 --> 00:00:04,250\r\nHello world\r\n\r\n2\r\n0:01:05,000 --> 0:01:09,100\r\nSecond cue\r\n"
	vtt := SRTToVTT([]byte(utf8SRT))
	if !strings.HasPrefix(vtt, "WEBVTT\n\n") {
		t.Fatalf("missing WEBVTT header: %q", vtt)
	}
	if !strings.Contains(vtt, "00:00:01.500 --> 00:00:04.250") {
		t.Fatalf("timestamp not converted: %q", vtt)
	}
	if !strings.Contains(vtt, "00:01:05.000 --> 00:01:09.100") {
		t.Fatalf("single-digit hour not normalized: %q", vtt)
	}

	// Windows-1254 Turkish bytes: ğ(0xF0), ş(0xFE), ı(0xFD), İ(0xDD), ç(0xE7)
	win1254 := []byte{0x31, '\n', '0', '0', ':', '0', '0', ':', '0', '0', ',', '0', '0', '0', ' ', '-', '-', '>', ' ', '0', '0', ':', '0', '0', ':', '0', '2', ',', '0', '0', '0', '\n', 'G', 0xFC, 'n', 'a', 'y', 'd', 0xFD, 'n', ' ', 0xE7, 'a', 'y', ' ', 0xF0, 0xFE, 0xDD, '\n'}
	vttTR := SRTToVTT(win1254)
	if !strings.Contains(vttTR, "Günaydın çay ğşİ") {
		t.Fatalf("Turkish Windows-1254 fallback failed: %q", vttTR)
	}
}

func TestPairSubtitlesPrefersVTT(t *testing.T) {
	subs := PairSubtitles("1. Agenda Covered.mp4", []string{
		"/dir/1. Agenda Covered.srt",
		"/dir/1. Agenda Covered.vtt",
		"/dir/1. Agenda Covered.tr.srt",
		"/dir/2. Other Lecture.vtt",
	})
	if len(subs) != 2 {
		t.Fatalf("expected 2 deduplicated subtitles, got %d: %+v", len(subs), subs)
	}
	if subs[0].Format != "vtt" || subs[0].LangCode != "en" || !subs[0].IsDefault {
		t.Fatalf("expected .vtt preferred as default, got %+v", subs[0])
	}
	if subs[1].Format != "srt" || subs[1].LangCode != "tr" {
		t.Fatalf("expected Turkish .srt second, got %+v", subs[1])
	}
}

func TestProbeAndThumbnailWithFFmpeg(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	ffprobePath, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not installed")
	}

	dir := t.TempDir()
	vid := filepath.Join(dir, "sample.mp4")
	cmd := exec.Command(ffmpegPath, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=duration=2:size=320x240:rate=15",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", vid)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate sample mp4: %v (%s)", err, string(out))
	}

	info, err := Probe(context.Background(), ffprobePath, vid)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if info.PlaybackMode != PlaybackDirect || info.Width != 320 || info.Height != 240 || info.DurationSec < 1.5 {
		t.Fatalf("unexpected probe info: %+v", info)
	}

	gen := NewThumbGenerator(ffmpegPath, filepath.Join(dir, "thumbs"), "none")
	thumbPath, err := gen.Ensure(context.Background(), 42, vid, info.DurationSec)
	if err != nil {
		t.Fatalf("ThumbGenerator.Ensure: %v", err)
	}
	if filepath.Base(thumbPath) != "42.jpg" {
		t.Fatalf("unexpected thumb path: %s", thumbPath)
	}
}
