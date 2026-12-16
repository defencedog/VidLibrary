package stream

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"testing"

	"vidlibrary/internal/media"
)

func TestServeDirectAndFFmpegStream(t *testing.T) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}

	dir := t.TempDir()
	vid := filepath.Join(dir, "clip.mp4")
	cmd := exec.Command(ffmpegPath, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc=duration=1:size=160x120:rate=10",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", vid)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create mp4: %v (%s)", err, string(out))
	}

	// Tier 1: Direct Range request
	req := httptest.NewRequest(http.MethodGet, "/stream", nil)
	req.Header.Set("Range", "bytes=0-127")
	rec := httptest.NewRecorder()
	ServeDirect(rec, req, vid)
	if rec.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d", rec.Code)
	}
	if rec.Body.Len() != 128 {
		t.Fatalf("expected 128 bytes, got %d", rec.Body.Len())
	}

	// Tier 2: Remux fMP4 stream
	req2 := httptest.NewRequest(http.MethodGet, "/stream", nil)
	rec2 := httptest.NewRecorder()
	ServeFFmpegStream(rec2, req2, ffmpegPath, vid, media.PlaybackRemux, false, "none", 0)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for remux stream, got %d", rec2.Code)
	}
	if rec2.Body.Len() < 100 {
		t.Fatalf("expected fMP4 payload, got %d bytes", rec2.Body.Len())
	}
}
