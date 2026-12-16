package media

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	PlaybackDirect = "direct"
	PlaybackRemux  = "remux"
	PlaybackLive   = "live"
)

var VideoExtensions = map[string]struct{}{
	".mp4": {}, ".m4v": {}, ".mkv": {}, ".webm": {}, ".mov": {},
	".avi": {}, ".wmv": {}, ".flv": {}, ".f4v": {}, ".mpg": {},
	".mpeg": {}, ".m2ts": {}, ".mts": {}, ".ts": {}, ".vob": {},
	".asf": {}, ".ogv": {}, ".3gp": {}, ".rm": {}, ".rmvb": {},
}

var SubtitleExtensions = map[string]struct{}{
	".vtt": {}, ".srt": {},
}

var pdfExtensions = map[string]struct{}{".pdf": {}}
var audioExtensions = map[string]struct{}{".mp3": {}, ".m4a": {}, ".wav": {}, ".ogg": {}, ".flac": {}}
var docExtensions = map[string]struct{}{
	".docx": {}, ".doc": {}, ".xlsx": {}, ".xls": {}, ".pptx": {}, ".ppt": {},
	".txt": {}, ".md": {}, ".csv": {}, ".epub": {}, ".py": {}, ".ipynb": {},
	".hsc": {}, ".dwg": {}, ".dxf": {}, ".html": {}, ".htm": {},
}
var archiveExtensions = map[string]struct{}{".zip": {}, ".rar": {}, ".7z": {}}

func IsVideoExt(name string) bool {
	_, ok := VideoExtensions[strings.ToLower(filepath.Ext(name))]
	return ok
}

func IsSubtitleExt(name string) bool {
	_, ok := SubtitleExtensions[strings.ToLower(filepath.Ext(name))]
	return ok
}

// ArtifactKind classifies non-video companion files. Returns "" if ignored (e.g. .swf, .exe, .tmp).
func ArtifactKind(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if _, ok := pdfExtensions[ext]; ok {
		return "pdf"
	}
	if _, ok := audioExtensions[ext]; ok {
		return "audio"
	}
	if _, ok := docExtensions[ext]; ok {
		return "doc"
	}
	if _, ok := archiveExtensions[ext]; ok {
		return "archive"
	}
	return ""
}

type ProbeInfo struct {
	DurationSec   float64
	Width         int
	Height        int
	VideoCodec    string
	AudioCodec    string
	HasAudio      bool
	PlaybackMode  string
	AudioNeedsAAC bool
}

type ffprobeOutput struct {
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
	Streams []struct {
		CodecType string `json:"codec_type"`
		CodecName string `json:"codec_name"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
		Duration  string `json:"duration"`
	} `json:"streams"`
}

// ClassifyPlayback determines direct / remux / live tier from extension and codecs.
func ClassifyPlayback(ext, vCodec, aCodec string, hasAudio bool) (mode string, audioNeedsAAC bool) {
	ext = strings.ToLower(ext)
	vCodec = strings.ToLower(strings.TrimSpace(vCodec))
	aCodec = strings.ToLower(strings.TrimSpace(aCodec))

	browserContainer := ext == ".mp4" || ext == ".m4v" || ext == ".webm" || ext == ".mov"
	browserVideo := vCodec == "h264" || vCodec == "vp8" || vCodec == "vp9" || vCodec == "av1" || vCodec == "hevc"
	browserAudio := !hasAudio || aCodec == "" || aCodec == "aac" || aCodec == "mp3" || aCodec == "opus" || aCodec == "vorbis" || aCodec == "flac"

	if !browserVideo {
		return PlaybackLive, hasAudio
	}
	if browserContainer && browserAudio {
		return PlaybackDirect, false
	}
	return PlaybackRemux, hasAudio && !browserAudio
}

// DefaultPlaybackModeForExt gives a sensible fast initial guess before ffprobe finishes.
func DefaultPlaybackModeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".mp4", ".m4v", ".webm", ".mov":
		return PlaybackDirect
	case ".mkv", ".ts", ".m2ts", ".mts":
		return PlaybackRemux
	default:
		return PlaybackLive
	}
}

// Probe runs ffprobe on a video file to extract duration, resolution, codecs, and playback tier.
func Probe(ctx context.Context, ffprobePath, filePath string) (*ProbeInfo, error) {
	if ffprobePath == "" {
		ext := strings.ToLower(filepath.Ext(filePath))
		return &ProbeInfo{PlaybackMode: DefaultPlaybackModeForExt(ext)}, fmt.Errorf("ffprobe not configured")
	}
	pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	cmd := exec.CommandContext(pctx, ffprobePath,
		"-v", "error",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		filePath,
	)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe failed: %w", err)
	}
	var parsed ffprobeOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, fmt.Errorf("parse ffprobe json: %w", err)
	}

	info := &ProbeInfo{}
	if parsed.Format.Duration != "" && parsed.Format.Duration != "N/A" {
		if d, err := strconv.ParseFloat(parsed.Format.Duration, 64); err == nil && d > 0 {
			info.DurationSec = d
		}
	}
	for _, st := range parsed.Streams {
		switch st.CodecType {
		case "video":
			if info.VideoCodec == "" {
				info.VideoCodec = strings.ToLower(st.CodecName)
				info.Width = st.Width
				info.Height = st.Height
				if info.DurationSec == 0 && st.Duration != "" && st.Duration != "N/A" {
					if d, err := strconv.ParseFloat(st.Duration, 64); err == nil && d > 0 {
						info.DurationSec = d
					}
				}
			}
		case "audio":
			if !info.HasAudio {
				info.HasAudio = true
				info.AudioCodec = strings.ToLower(st.CodecName)
			}
		}
	}

	mode, needAAC := ClassifyPlayback(filepath.Ext(filePath), info.VideoCodec, info.AudioCodec, info.HasAudio)
	info.PlaybackMode = mode
	info.AudioNeedsAAC = needAAC
	return info, nil
}

// HWAccelInputArgs returns ffmpeg input acceleration args for a given hwaccel mode.
func HWAccelInputArgs(hwaccel string) []string {
	switch strings.ToLower(strings.TrimSpace(hwaccel)) {
	case "qsv":
		return []string{"-hwaccel", "qsv"}
	case "d3d11va":
		return []string{"-hwaccel", "d3d11va"}
	case "dxva2":
		return []string{"-hwaccel", "dxva2"}
	case "cuda":
		return []string{"-hwaccel", "cuda"}
	case "vaapi":
		return []string{"-hwaccel", "vaapi"}
	case "rkmpp":
		return []string{"-hwaccel", "rkmpp"}
	case "drm":
		return []string{"-hwaccel", "drm"}
	default:
		return nil
	}
}
