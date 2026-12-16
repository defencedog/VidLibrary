package media

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// ThumbGenerator lazily generates and caches JPEG thumbnails with per-video deduplication.
type ThumbGenerator struct {
	FFmpegPath string
	ThumbsDir  string
	HWAccel    string

	mu       sync.Mutex
	inflight map[int64]*thumbCall
}

type thumbCall struct {
	done chan struct{}
	err  error
}

func NewThumbGenerator(ffmpegPath, thumbsDir, hwaccel string) *ThumbGenerator {
	_ = os.MkdirAll(thumbsDir, 0o755)
	return &ThumbGenerator{
		FFmpegPath: ffmpegPath,
		ThumbsDir:  thumbsDir,
		HWAccel:    hwaccel,
		inflight:   make(map[int64]*thumbCall),
	}
}

func (g *ThumbGenerator) ThumbPath(videoID int64) string {
	return filepath.Join(g.ThumbsDir, fmt.Sprintf("%d.jpg", videoID))
}

// Ensure generates the JPEG thumbnail for videoID if not already cached on disk.
func (g *ThumbGenerator) Ensure(ctx context.Context, videoID int64, videoPath string, durationSec float64) (string, error) {
	dst := g.ThumbPath(videoID)
	if fi, err := os.Stat(dst); err == nil && fi.Size() > 0 {
		return dst, nil
	}
	if g.FFmpegPath == "" {
		return "", fmt.Errorf("ffmpeg not configured")
	}

	g.mu.Lock()
	if call, ok := g.inflight[videoID]; ok {
		g.mu.Unlock()
		select {
		case <-call.done:
			return dst, call.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	call := &thumbCall{done: make(chan struct{})}
	g.inflight[videoID] = call
	g.mu.Unlock()

	err := g.generate(ctx, dst, videoPath, durationSec)

	g.mu.Lock()
	call.err = err
	close(call.done)
	delete(g.inflight, videoID)
	g.mu.Unlock()

	if err != nil {
		return "", err
	}
	return dst, nil
}

func (g *ThumbGenerator) generate(ctx context.Context, dst, videoPath string, durationSec float64) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	seekSec := 3.0
	if durationSec > 10 {
		seekSec = durationSec * 0.15
		if seekSec > 45 {
			seekSec = 45
		}
	} else if durationSec > 0 && durationSec <= 10 {
		seekSec = durationSec * 0.3
	}

	tmp := dst + ".tmp.jpg"
	defer os.Remove(tmp)

	run := func(hw string, seek float64) error {
		tctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		args := []string{"-hide_banner", "-loglevel", "error", "-y"}
		args = append(args, HWAccelInputArgs(hw)...)
		if seek > 0.1 {
			args = append(args, "-ss", fmt.Sprintf("%.2f", seek))
		}
		args = append(args,
			"-i", videoPath,
			"-frames:v", "1",
			"-vf", "scale=480:-2",
			"-q:v", "5",
			tmp,
		)
		cmd := exec.CommandContext(tctx, g.FFmpegPath, args...)
		if err := cmd.Run(); err != nil {
			return err
		}
		fi, err := os.Stat(tmp)
		if err != nil || fi.Size() == 0 {
			return fmt.Errorf("empty thumbnail output")
		}
		return nil
	}

	// Try configured hwaccel first (if any), fallback to CPU, then fallback to frame 0.
	var err error
	if g.HWAccel != "" && g.HWAccel != "none" {
		err = run(g.HWAccel, seekSec)
	} else {
		err = run("none", seekSec)
	}
	if err != nil && g.HWAccel != "" && g.HWAccel != "none" {
		err = run("none", seekSec)
	}
	if err != nil && seekSec > 0.1 {
		err = run("none", 0)
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}
