package web

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"vidlibrary/internal/auth"
	"vidlibrary/internal/db"
	"vidlibrary/internal/media"
	"vidlibrary/internal/stream"
)

func (s *Server) handleListCourses(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	q := r.URL.Query()
	rootID, _ := strconv.ParseInt(q.Get("root_id"), 10, 64)

	courses, err := s.ldb.ListCourses(db.CourseFilter{
		UserID:       u.ID,
		RootID:       rootID,
		Query:        q.Get("q"),
		TagIDs:       parseIDList(q.Get("tags")),
		UntaggedOnly: q.Get("untagged") == "1" || q.Get("untagged") == "true",
		Sort:         q.Get("sort"),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if courses == nil {
		courses = []db.Course{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"courses": courses})
}

func (s *Server) handleGetCourse(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	course, err := s.ldb.GetCourse(id, u.ID)
	if err != nil {
		mapDBErr(w, err)
		return
	}
	vids, _, err := s.ldb.ListVideos(db.VideoFilter{
		UserID:   u.ID,
		CourseID: &id,
		Sort:     "course",
		Limit:    2000,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if vids == nil {
		vids = []db.Video{}
	}
	arts, err := s.ldb.ListArtifactsByCourse(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if arts == nil {
		arts = []db.Artifact{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"course":    course,
		"videos":    vids,
		"artifacts": arts,
	})
}

func (s *Server) handleListVideos(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	q := r.URL.Query()
	rootID, _ := strconv.ParseInt(q.Get("root_id"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	var courseIDPtr *int64
	if cidStr := strings.TrimSpace(q.Get("course_id")); cidStr != "" {
		if cid, err := strconv.ParseInt(cidStr, 10, 64); err == nil && cid > 0 {
			courseIDPtr = &cid
		}
	}

	vids, total, err := s.ldb.ListVideos(db.VideoFilter{
		UserID:       u.ID,
		RootID:       rootID,
		CourseID:     courseIDPtr,
		OnlyUncat:    q.Get("uncategorised") == "1" || q.Get("uncategorised") == "true",
		Query:        q.Get("q"),
		TagIDs:       parseIDList(q.Get("tags")),
		UntaggedOnly: q.Get("untagged") == "1" || q.Get("untagged") == "true",
		HasSubtitles: q.Get("subtitles") == "1" || q.Get("subtitles") == "true",
		Watched:      q.Get("watched"),
		Sort:         q.Get("sort"),
		Limit:        limit,
		Offset:       offset,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if vids == nil {
		vids = []db.Video{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"videos": vids,
		"total":  total,
	})
}

func (s *Server) handleGetVideo(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	v, err := s.ldb.GetVideo(id, u.ID)
	if err != nil {
		mapDBErr(w, err)
		return
	}
	// If the video hasn't been probed yet, probe on demand so playback mode & duration are accurate immediately!
	if !v.Probed && s.cfg.FFprobePath != "" {
		if info, perr := media.Probe(r.Context(), s.cfg.FFprobePath, v.FilePath); perr == nil && info != nil {
			v.DurationSec = info.DurationSec
			v.Width = info.Width
			v.Height = info.Height
			v.VideoCodec = info.VideoCodec
			v.AudioCodec = info.AudioCodec
			v.PlaybackMode = info.PlaybackMode
			v.AudioNeedsAAC = info.AudioNeedsAAC
			v.Probed = true
			aac := 0
			if info.AudioNeedsAAC {
				aac = 1
			}
			_, _ = s.ldb.SQL.Exec(`UPDATE videos SET duration_sec=?, width=?, height=?, video_codec=?, audio_codec=?, playback_mode=?, audio_needs_aac=?, probed=1 WHERE id=?`,
				info.DurationSec, info.Width, info.Height, info.VideoCodec, info.AudioCodec, info.PlaybackMode, aac, v.ID)
		}
	}
	if v.Subtitles == nil {
		v.Subtitles = []db.Subtitle{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"video": v})
}

func (s *Server) handleStreamVideo(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := pathID(r, "id")
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	v, err := s.ldb.GetVideo(id, u.ID)
	if err != nil {
		http.Error(w, "video not found", http.StatusNotFound)
		return
	}

	mode := v.PlaybackMode
	if override := strings.TrimSpace(r.URL.Query().Get("mode")); override == media.PlaybackDirect || override == media.PlaybackRemux || override == media.PlaybackLive {
		mode = override
	}
	startSec, _ := strconv.ParseFloat(r.URL.Query().Get("start"), 64)

	if mode == media.PlaybackDirect && startSec <= 0.01 {
		stream.ServeDirect(w, r, v.FilePath)
		return
	}
	if mode == media.PlaybackDirect {
		// Direct mode ignores ?start because browser handles HTTP Range natively.
		stream.ServeDirect(w, r, v.FilePath)
		return
	}
	stream.ServeFFmpegStream(w, r, s.cfg.FFmpegPath, v.FilePath, mode, v.AudioNeedsAAC, s.cfg.HWAccel, startSec)
}

func (s *Server) handleVideoThumb(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := pathID(r, "id")
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return
	}
	v, err := s.ldb.GetVideo(id, u.ID)
	if err != nil {
		http.Error(w, "video not found", http.StatusNotFound)
		return
	}
	thumbPath, err := s.thumbs.Ensure(r.Context(), v.ID, v.FilePath, v.DurationSec)
	if err != nil {
		http.Error(w, "thumbnail unavailable", http.StatusNotFound)
		return
	}
	if !v.ThumbReady {
		_ = s.ldb.MarkVideoThumbReady(v.ID)
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, thumbPath)
}

func (s *Server) handleSaveProgress(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		PositionSec float64 `json:"position_sec"`
		DurationSec float64 `json:"duration_sec"`
		Completed   *bool   `json:"completed,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	comp, err := s.ldb.UpsertWatchProgress(u.ID, id, req.PositionSec, req.DurationSec, req.Completed)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"completed": comp})
}

func (s *Server) handleDeleteProgress(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.ldb.DeleteWatchProgress(u.ID, id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSubtitleVTT(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		http.Error(w, "invalid subtitle id", http.StatusBadRequest)
		return
	}
	sub, err := s.ldb.GetSubtitle(id)
	if err != nil {
		http.Error(w, "subtitle not found", http.StatusNotFound)
		return
	}
	vtt, err := media.ReadSubtitleAsVTT(sub.FilePath)
	if err != nil {
		http.Error(w, "subtitle file unavailable", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write([]byte(vtt))
}

func (s *Server) handleListArtifacts(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	rootID, _ := strconv.ParseInt(q.Get("root_id"), 10, 64)
	arts, err := s.ldb.ListUncategorisedArtifacts(rootID, q.Get("q"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if arts == nil {
		arts = []db.Artifact{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"artifacts": arts})
}

func (s *Server) handleArtifactDownload(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		http.Error(w, "invalid artifact id", http.StatusBadRequest)
		return
	}
	a, err := s.ldb.GetArtifact(id)
	if err != nil {
		http.Error(w, "artifact not found", http.StatusNotFound)
		return
	}
	f, err := os.Open(a.FilePath)
	if err != nil {
		http.Error(w, "file unavailable", http.StatusNotFound)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		http.Error(w, "file unavailable", http.StatusNotFound)
		return
	}
	safeName := strings.ReplaceAll(a.Filename, `"`, `'`)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, safeName))
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, a.Filename, fi.ModTime(), f)
}

func (s *Server) handleArtifactView(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		http.Error(w, "invalid artifact id", http.StatusBadRequest)
		return
	}
	a, err := s.ldb.GetArtifact(id)
	if err != nil {
		http.Error(w, "artifact not found", http.StatusNotFound)
		return
	}
	if !a.CanInline {
		http.Error(w, "inline view is only supported for PDF and audio artifacts", http.StatusForbidden)
		return
	}
	f, err := os.Open(a.FilePath)
	if err != nil {
		http.Error(w, "file unavailable", http.StatusNotFound)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.IsDir() {
		http.Error(w, "file unavailable", http.StatusNotFound)
		return
	}

	switch strings.ToLower(filepath.Ext(a.FilePath)) {
	case ".pdf":
		w.Header().Set("Content-Type", "application/pdf")
	case ".mp3":
		w.Header().Set("Content-Type", "audio/mpeg")
	case ".m4a":
		w.Header().Set("Content-Type", "audio/mp4")
	case ".wav":
		w.Header().Set("Content-Type", "audio/wav")
	case ".ogg":
		w.Header().Set("Content-Type", "audio/ogg")
	case ".flac":
		w.Header().Set("Content-Type", "audio/flac")
	}
	safeName := strings.ReplaceAll(a.Filename, `"`, `'`)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename="%s"`, safeName))
	http.ServeContent(w, r, a.Filename, fi.ModTime(), f)
}

func (s *Server) handleListTags(w http.ResponseWriter, r *http.Request) {
	tags, err := s.ldb.ListTags()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if tags == nil {
		tags = []db.Tag{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tags": tags})
}
