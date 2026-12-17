package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"vidlibrary/internal/auth"
	"vidlibrary/internal/config"
	"vidlibrary/internal/db"
	"vidlibrary/internal/media"
	"vidlibrary/internal/scanner"
)

func newTestServer(t *testing.T) (*Server, *db.LibraryDB, *db.ChatDB, string) {
	t.Helper()
	tmp := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.DataDir = filepath.Join(tmp, "data")

	ldb, err := db.OpenLibraryDB(cfg.LibraryDBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ldb.Close() })

	cdb, err := db.OpenChatDB(cfg.ChatDBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cdb.Close() })

	authMgr := auth.NewManager(ldb)
	thumbs := media.NewThumbGenerator("", cfg.ThumbsDir(), "none")
	sc := scanner.New(ldb, "", thumbs, 2)
	srv := NewServer(cfg, ldb, cdb, authMgr, sc, thumbs)
	return srv, ldb, cdb, tmp
}

func doJSON(t *testing.T, h http.Handler, method, url string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, url, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestEndToEndAuthRolesTagsPlaylistsArtifactsChat(t *testing.T) {
	srv, ldb, _, tmp := newTestServer(t)
	h := srv.Handler()

	// 1. First-run status requires setup
	rec := doJSON(t, h, http.MethodGet, "/api/auth/status", nil, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"needs_setup":true`) {
		t.Fatalf("expected needs_setup=true, got %d %s", rec.Code, rec.Body.String())
	}

	// 2. Unauthenticated access to courses must fail with 401
	rec = doJSON(t, h, http.MethodGet, "/api/courses", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /api/courses, got %d", rec.Code)
	}

	// 3. One-time Admin setup
	rec = doJSON(t, h, http.MethodPost, "/api/auth/setup", map[string]string{
		"username":     "usama",
		"display_name": "Usama Admin",
		"password":     "adminpass",
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("setup failed: %d %s", rec.Code, rec.Body.String())
	}
	adminCookie := rec.Result().Cookies()[0]

	// Second setup attempt must be forbidden
	rec = doJSON(t, h, http.MethodPost, "/api/auth/setup", map[string]string{
		"username": "hacker", "password": "password123",
	}, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on second setup, got %d", rec.Code)
	}

	// 4. Admin creates a viewer
	rec = doJSON(t, h, http.MethodPost, "/api/admin/users", map[string]string{
		"username":     "ali",
		"display_name": "Ali",
		"password":     "viewerpass",
		"role":         "viewer",
	}, adminCookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create viewer failed: %d %s", rec.Code, rec.Body.String())
	}

	// Viewer logs in
	rec = doJSON(t, h, http.MethodPost, "/api/auth/login", map[string]string{
		"username": "ali", "password": "viewerpass",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer login failed: %d %s", rec.Code, rec.Body.String())
	}
	viewerCookie := rec.Result().Cookies()[0]

	// Viewer cannot create tags or flush chat
	if r := doJSON(t, h, http.MethodPost, "/api/admin/tags", map[string]string{"name": "Piping"}, viewerCookie); r.Code != http.StatusForbidden {
		t.Fatalf("viewer should get 403 on tag create, got %d", r.Code)
	}
	if r := doJSON(t, h, http.MethodPost, "/api/admin/chat/flush", map[string]any{"mode": "clear_all"}, viewerCookie); r.Code != http.StatusForbidden {
		t.Fatalf("viewer should get 403 on chat flush, got %d", r.Code)
	}

	// 5. Create sample media dir & scan
	mediaDir := filepath.Join(tmp, "CoursesRoot")
	sampleFiles := map[string]string{
		"Piping Basics/1 - Intro/1 - Lesson.mp4":      "fake-mp4-data",
		"Piping Basics/1 - Intro/1 - Lesson.srt":      "1\n00:00:00,000 --> 00:00:02,000\nMerhaba\n",
		"Piping Basics/1 - Intro/1 - Handbook.pdf":    "%PDF-1.4 sample",
		"Piping Basics/1 - Intro/1 - Sheet.xlsx":      "xlsx-bytes",
		"Piping Basics/1 - Intro/1 - Dialogue.mp3":    "mp3-bytes",
		"loose_clip.mp4":                              "loose-mp4",
	}
	for rel, content := range sampleFiles {
		full := filepath.Join(mediaDir, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		_ = os.WriteFile(full, []byte(content), 0o644)
	}

	root, err := ldb.AddLibraryRoot(mediaDir, "Engg", "courses")
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.scanner.ScanRootSync(context.Background(), root.ID); err != nil {
		t.Fatal(err)
	}

	// 6. Admin tags the course -> filtering videos by that tag must return course videos!
	courses, _ := ldb.ListCourses(db.CourseFilter{UserID: 1})
	if len(courses) != 1 {
		t.Fatalf("expected 1 course, got %d", len(courses))
	}
	courseID := courses[0].ID

	rec = doJSON(t, h, http.MethodPut, "/api/admin/courses/"+strconv.FormatInt(courseID, 10)+"/tags", map[string]any{
		"tag_names": []string{"Piping", "Chemical"},
	}, adminCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("set course tags: %d %s", rec.Code, rec.Body.String())
	}

	tags, _ := ldb.ListTags()
	if len(tags) != 2 {
		t.Fatalf("expected 2 flat tags, got %d", len(tags))
	}

	// Viewer filters videos by course tag -> gets the course video
	rec = doJSON(t, h, http.MethodGet, "/api/videos?tags="+strconv.FormatInt(tags[0].ID, 10), nil, viewerCookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "1 - Lesson") {
		t.Fatalf("expected inherited course tag match, got %d %s", rec.Code, rec.Body.String())
	}

	// 7. Subtitle endpoint converts .srt -> WEBVTT
	vids, _, _ := ldb.ListVideos(db.VideoFilter{UserID: 2, CourseID: &courseID})
	vDetail, _ := ldb.GetVideo(vids[0].ID, 2)
	subID := vDetail.Subtitles[0].ID
	rec = doJSON(t, h, http.MethodGet, "/api/subtitles/"+strconv.FormatInt(subID, 10)+".vtt", nil, viewerCookie)
	if rec.Code != 200 || !strings.HasPrefix(rec.Body.String(), "WEBVTT") {
		t.Fatalf("expected WebVTT subtitle, got %d %q", rec.Code, rec.Body.String())
	}

	// 8. Artifacts: PDF & MP3 allow inline /view; XLSX allows /download only (403 on /view)
	arts, _ := ldb.ListArtifactsByCourse(courseID)
	for _, a := range arts {
		dl := doJSON(t, h, http.MethodGet, "/api/artifacts/"+strconv.FormatInt(a.ID, 10)+"/download", nil, viewerCookie)
		if dl.Code != 200 {
			t.Fatalf("download failed for %s: %d", a.Filename, dl.Code)
		}
		vw := doJSON(t, h, http.MethodGet, "/api/artifacts/"+strconv.FormatInt(a.ID, 10)+"/view", nil, viewerCookie)
		if a.Kind == "pdf" || a.Kind == "audio" {
			if vw.Code != 200 {
				t.Fatalf("expected 200 inline view for %s, got %d", a.Filename, vw.Code)
			}
		} else if vw.Code != http.StatusForbidden {
			t.Fatalf("expected 403 inline view for non-pdf/audio %s, got %d", a.Filename, vw.Code)
		}
	}

	// 9. Viewer creates private playlist -> Admin cannot see it until viewer shares it
	rec = doJSON(t, h, http.MethodPost, "/api/playlists", map[string]any{
		"name": "My Study Queue", "is_public": false,
	}, viewerCookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create playlist: %d %s", rec.Code, rec.Body.String())
	}
	var plResp struct {
		Playlist db.Playlist `json:"playlist"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &plResp)

	// Admin cannot read viewer's private playlist
	rec = doJSON(t, h, http.MethodGet, "/api/playlists/"+strconv.FormatInt(plResp.Playlist.ID, 10), nil, adminCookie)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for private playlist, got %d", rec.Code)
	}

	// Viewer shares playlist -> Admin can now view it (read-only)
	rec = doJSON(t, h, http.MethodPut, "/api/playlists/"+strconv.FormatInt(plResp.Playlist.ID, 10), map[string]any{
		"name": "My Study Queue", "is_public": true,
	}, viewerCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("share playlist: %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/api/playlists/"+strconv.FormatInt(plResp.Playlist.ID, 10), nil, adminCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for shared playlist, got %d", rec.Code)
	}

	// 10. Watch progress & Remove from Continue Watching
	vidIDStr := strconv.FormatInt(vids[0].ID, 10)
	rec = doJSON(t, h, http.MethodPost, "/api/videos/"+vidIDStr+"/progress", map[string]any{
		"position_sec": 30, "duration_sec": 200,
	}, viewerCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("save progress failed: %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/api/videos?watched=in_progress", nil, viewerCookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "1 - Lesson") {
		t.Fatalf("expected video in continue watching, got %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodDelete, "/api/videos/"+vidIDStr+"/progress", nil, viewerCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete progress failed: %d", rec.Code)
	}
	rec = doJSON(t, h, http.MethodGet, "/api/videos?watched=in_progress", nil, viewerCookie)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "1 - Lesson") {
		t.Fatalf("expected video removed from continue watching, got %d %s", rec.Code, rec.Body.String())
	}

	// 11. Public Chat: viewer shares a course link, Admin posts & flushes
	rec = doJSON(t, h, http.MethodPost, "/api/chat/messages", map[string]any{
		"body": "Great piping intro!", "ref_type": "course", "ref_id": courseID,
	}, viewerCookie)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), "Piping Basics") {
		t.Fatalf("post chat message failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/api/admin/chat/flush", map[string]any{
		"mode": "clear_all",
	}, adminCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin flush chat failed: %d %s", rec.Code, rec.Body.String())
	}

	// 12. Untagged filter, Merge Tags, Health Diagnostics, Orphan Thumbs & DB Compact
	// Viewer must be denied all new admin endpoints
	if r := doJSON(t, h, http.MethodGet, "/api/admin/health", nil, viewerCookie); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer on /api/admin/health, got %d", r.Code)
	}
	if r := doJSON(t, h, http.MethodPost, "/api/admin/tags/merge", map[string]any{"source_tag_id": 1, "target_tag_id": 2}, viewerCookie); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer on /api/admin/tags/merge, got %d", r.Code)
	}
	if r := doJSON(t, h, http.MethodPost, "/api/admin/db/compact", nil, viewerCookie); r.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer on /api/admin/db/compact, got %d", r.Code)
	}

	// Untagged courses should be 0 (Piping Basics is tagged), untagged videos should be 1 (loose_clip.mp4)
	rec = doJSON(t, h, http.MethodGet, "/api/courses?untagged=1", nil, viewerCookie)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "Piping Basics") {
		t.Fatalf("expected tagged course excluded from untagged=1, got %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodGet, "/api/videos?untagged=1", nil, viewerCookie)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "loose_clip") || strings.Contains(rec.Body.String(), "1 - Lesson") {
		t.Fatalf("expected only loose_clip in untagged videos, got %d %s", rec.Code, rec.Body.String())
	}

	// Merge tags[0] -> tags[1]
	rec = doJSON(t, h, http.MethodPost, "/api/admin/tags/merge", map[string]any{
		"source_tag_id": tags[0].ID,
		"target_tag_id": tags[1].ID,
	}, adminCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("merge tags failed: %d %s", rec.Code, rec.Body.String())
	}
	remainingTags, _ := ldb.ListTags()
	if len(remainingTags) != 1 || remainingTags[0].ID != tags[1].ID {
		t.Fatalf("expected 1 tag left after merge, got %+v", remainingTags)
	}

	// Create an orphan thumbnail and verify health + clean-orphans + compact
	_ = os.MkdirAll(srv.cfg.ThumbsDir(), 0o755)
	_ = os.WriteFile(filepath.Join(srv.cfg.ThumbsDir(), "88888.jpg"), []byte("orphan-jpg"), 0o644)
	rec = doJSON(t, h, http.MethodGet, "/api/admin/health", nil, adminCookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"orphan_thumb_count":1`) {
		t.Fatalf("expected orphan_thumb_count:1 in health, got %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/api/admin/thumbs/clean-orphans", nil, adminCookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"removed":1`) {
		t.Fatalf("expected removed:1 from clean-orphans, got %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, h, http.MethodPost, "/api/admin/db/compact", nil, adminCookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"after_bytes"`) {
		t.Fatalf("compact failed: %d %s", rec.Code, rec.Body.String())
	}
}
