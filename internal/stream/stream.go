package stream

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"vidlibrary/internal/media"
)

// ServeDirect serves a browser-native video file with full HTTP Range support (zero CPU).
func ServeDirect(w http.ResponseWriter, r *http.Request, filePath string) {
	f, err := os.Open(filePath)
	if err != nil {
		http.Error(w, fmt.Sprintf("open video: %v", err), http.StatusNotFound)
		return
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		http.Error(w, "video unavailable", http.StatusNotFound)
		return
	}

	switch strings.ToLower(filepath.Ext(filePath)) {
	case ".mp4", ".m4v":
		w.Header().Set("Content-Type", "video/mp4")
	case ".webm":
		w.Header().Set("Content-Type", "video/webm")
	case ".mov":
		w.Header().Set("Content-Type", "video/quicktime")
	default:
		w.Header().Set("Content-Type", "application/octet-stream")
	}

	http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
}

// BuildStreamArgs constructs ffmpeg arguments for Tier 2 (lossless remux) or Tier 3 (live fMP4 transcode).
func BuildStreamArgs(filePath, playbackMode string, audioNeedsAAC bool, hwaccel string, startSec float64) []string {
	args := []string{"-hide_banner", "-loglevel", "error"}
	if playbackMode == media.PlaybackLive && hwaccel != "" && hwaccel != "none" {
		args = append(args, media.HWAccelInputArgs(hwaccel)...)
	}
	if startSec > 0.05 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", startSec))
	}
	args = append(args, "-i", filePath, "-map", "0:v:0", "-map", "0:a:0?")

	if playbackMode == media.PlaybackRemux {
		args = append(args, "-c:v", "copy")
		if audioNeedsAAC {
			args = append(args, "-c:a", "aac", "-b:a", "128k", "-ac", "2")
		} else {
			args = append(args, "-c:a", "copy")
		}
	} else {
		// Tier 3 live low-latency transcode for legacy codecs (.wmv, old .flv, .avi, etc.).
		args = append(args,
			"-c:v", "libx264",
			"-preset", "ultrafast",
			"-tune", "zerolatency",
			"-crf", "25",
			"-pix_fmt", "yuv420p",
			"-vf", "scale=-2:'min(720,ih)'",
			"-g", "30",
			"-c:a", "aac",
			"-b:a", "128k",
			"-ac", "2",
		)
	}

	args = append(args,
		"-movflags", "frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4",
		"pipe:1",
	)
	return args
}

// ServeFFmpegStream streams fragmented MP4 from ffmpeg stdout with automatic CPU fallback if hwaccel fails.
func ServeFFmpegStream(w http.ResponseWriter, r *http.Request, ffmpegPath, filePath, playbackMode string, audioNeedsAAC bool, hwaccel string, startSec float64) {
	if r.Method == http.MethodHead {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Accept-Ranges", "none")
		w.WriteHeader(http.StatusOK)
		return
	}
	if ffmpegPath == "" {
		http.Error(w, "ffmpeg not configured", http.StatusServiceUnavailable)
		return
	}
	if startSec < 0 {
		startSec = 0
	}

	tryStream := func(hw string) (wroteAny bool, err error) {
		ctx := r.Context()
		args := BuildStreamArgs(filePath, playbackMode, audioNeedsAAC, hw, startSec)
		cmd := exec.CommandContext(ctx, ffmpegPath, args...)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			return false, err
		}
		if err := cmd.Start(); err != nil {
			return false, err
		}

		buf := make([]byte, 32*1024)
		for {
			n, rerr := stdout.Read(buf)
			if n > 0 {
				if !wroteAny {
					w.Header().Set("Content-Type", "video/mp4")
					w.Header().Set("Cache-Control", "no-store")
					w.Header().Set("Accept-Ranges", "none")
					w.WriteHeader(http.StatusOK)
					wroteAny = true
				}
				if _, werr := w.Write(buf[:n]); werr != nil {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
					return wroteAny, nil
				}
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return wroteAny, rerr
			}
		}
		werr := cmd.Wait()
		if !wroteAny && werr != nil {
			return false, werr
		}
		return wroteAny, nil
	}

	wrote, err := tryStream(hwaccel)
	if !wrote && err != nil && hwaccel != "" && hwaccel != "none" {
		wrote, err = tryStream("none")
	}
	if !wrote && err != nil {
		http.Error(w, fmt.Sprintf("stream failed: %v", err), http.StatusInternalServerError)
	}
}
