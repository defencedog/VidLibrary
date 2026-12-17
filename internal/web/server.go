package web

import (
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"vidlibrary/internal/auth"
	"vidlibrary/internal/config"
	"vidlibrary/internal/db"
	"vidlibrary/internal/media"
	"vidlibrary/internal/scanner"
)

//go:embed static/*
var staticFS embed.FS

// ChatEvent is broadcast via SSE to connected Public Chat clients.
type ChatEvent struct {
	Type      string          `json:"type"` // "message", "delete", "flush"
	Message   *db.ChatMessage `json:"message,omitempty"`
	MessageID int64           `json:"message_id,omitempty"`
}

type chatHub struct {
	mu   sync.Mutex
	subs map[chan ChatEvent]struct{}
}

func newChatHub() *chatHub {
	return &chatHub{subs: make(map[chan ChatEvent]struct{})}
}

func (h *chatHub) subscribe() chan ChatEvent {
	ch := make(chan ChatEvent, 32)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch
}

func (h *chatHub) unsubscribe(ch chan ChatEvent) {
	h.mu.Lock()
	delete(h.subs, ch)
	h.mu.Unlock()
	close(ch)
}

func (h *chatHub) broadcast(ev ChatEvent) {
	h.mu.Lock()
	for ch := range h.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	h.mu.Unlock()
}

// Server serves both the REST/SSE API and the embedded Web UI.
type Server struct {
	cfg     config.Config
	ldb     *db.LibraryDB
	cdb     *db.ChatDB
	auth    *auth.Manager
	scanner *scanner.Scanner
	thumbs  *media.ThumbGenerator
	chatHub *chatHub
	mux     *http.ServeMux
}

func NewServer(cfg config.Config, ldb *db.LibraryDB, cdb *db.ChatDB, authMgr *auth.Manager, sc *scanner.Scanner, thumbs *media.ThumbGenerator) *Server {
	s := &Server{
		cfg:     cfg,
		ldb:     ldb,
		cdb:     cdb,
		auth:    authMgr,
		scanner: sc,
		thumbs:  thumbs,
		chatHub: newChatHub(),
		mux:     http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) registerRoutes() {
	// Auth & first-run bootstrap (public)
	s.mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	s.mux.HandleFunc("POST /api/auth/setup", s.handleAuthSetup)
	s.mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	s.mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)

	// Authenticated viewer + admin routes
	s.mux.HandleFunc("GET /api/bootstrap", s.auth.RequireAuth(s.handleBootstrap))
	s.mux.HandleFunc("GET /api/courses", s.auth.RequireAuth(s.handleListCourses))
	s.mux.HandleFunc("GET /api/courses/{id}", s.auth.RequireAuth(s.handleGetCourse))
	s.mux.HandleFunc("GET /api/videos", s.auth.RequireAuth(s.handleListVideos))
	s.mux.HandleFunc("GET /api/videos/{id}", s.auth.RequireAuth(s.handleGetVideo))
	s.mux.HandleFunc("GET /api/videos/{id}/stream", s.auth.RequireAuth(s.handleStreamVideo))
	s.mux.HandleFunc("HEAD /api/videos/{id}/stream", s.auth.RequireAuth(s.handleStreamVideo))
	s.mux.HandleFunc("GET /api/videos/{id}/thumb", s.auth.RequireAuth(s.handleVideoThumb))
	s.mux.HandleFunc("POST /api/videos/{id}/progress", s.auth.RequireAuth(s.handleSaveProgress))
	s.mux.HandleFunc("DELETE /api/videos/{id}/progress", s.auth.RequireAuth(s.handleDeleteProgress))
	s.mux.HandleFunc("GET /api/subtitles/{id}", s.auth.RequireAuth(s.handleSubtitleVTT))
	s.mux.HandleFunc("GET /api/artifacts", s.auth.RequireAuth(s.handleListArtifacts))
	s.mux.HandleFunc("GET /api/artifacts/{id}/download", s.auth.RequireAuth(s.handleArtifactDownload))
	s.mux.HandleFunc("GET /api/artifacts/{id}/view", s.auth.RequireAuth(s.handleArtifactView))
	s.mux.HandleFunc("GET /api/tags", s.auth.RequireAuth(s.handleListTags))

	// Playlists (owner-controlled, optional public share)
	s.mux.HandleFunc("GET /api/playlists", s.auth.RequireAuth(s.handleListPlaylists))
	s.mux.HandleFunc("POST /api/playlists", s.auth.RequireAuth(s.handleCreatePlaylist))
	s.mux.HandleFunc("GET /api/playlists/{id}", s.auth.RequireAuth(s.handleGetPlaylist))
	s.mux.HandleFunc("PUT /api/playlists/{id}", s.auth.RequireAuth(s.handleUpdatePlaylist))
	s.mux.HandleFunc("DELETE /api/playlists/{id}", s.auth.RequireAuth(s.handleDeletePlaylist))
	s.mux.HandleFunc("POST /api/playlists/{id}/items", s.auth.RequireAuth(s.handleAddPlaylistItem))
	s.mux.HandleFunc("DELETE /api/playlists/{id}/items/{videoId}", s.auth.RequireAuth(s.handleRemovePlaylistItem))
	s.mux.HandleFunc("PUT /api/playlists/{id}/reorder", s.auth.RequireAuth(s.handleReorderPlaylist))

	// Public Chat (dedicated chat.db)
	s.mux.HandleFunc("GET /api/chat/messages", s.auth.RequireAuth(s.handleListChatMessages))
	s.mux.HandleFunc("POST /api/chat/messages", s.auth.RequireAuth(s.handlePostChatMessage))
	s.mux.HandleFunc("GET /api/chat/events", s.auth.RequireAuth(s.handleChatEvents))

	// Admin-only routes
	s.mux.HandleFunc("GET /api/admin/fs", s.auth.RequireAdmin(s.handleAdminFS))
	s.mux.HandleFunc("GET /api/admin/roots", s.auth.RequireAdmin(s.handleAdminListRoots))
	s.mux.HandleFunc("POST /api/admin/roots", s.auth.RequireAdmin(s.handleAdminAddRoot))
	s.mux.HandleFunc("PUT /api/admin/roots/{id}", s.auth.RequireAdmin(s.handleAdminUpdateRoot))
	s.mux.HandleFunc("DELETE /api/admin/roots/{id}", s.auth.RequireAdmin(s.handleAdminDeleteRoot))
	s.mux.HandleFunc("GET /api/admin/folders", s.auth.RequireAdmin(s.handleAdminListFolders))
	s.mux.HandleFunc("POST /api/admin/folders/mode", s.auth.RequireAdmin(s.handleAdminSetFolderMode))
	s.mux.HandleFunc("POST /api/admin/scan", s.auth.RequireAdmin(s.handleAdminStartScan))
	s.mux.HandleFunc("POST /api/admin/scan/cancel", s.auth.RequireAdmin(s.handleAdminCancelScan))
	s.mux.HandleFunc("GET /api/admin/scan/events", s.auth.RequireAdmin(s.handleAdminScanEvents))
	s.mux.HandleFunc("POST /api/admin/thumbs/batch", s.auth.RequireAdmin(s.handleAdminThumbBatch))
	s.mux.HandleFunc("POST /api/admin/thumbs/clean-orphans", s.auth.RequireAdmin(s.handleAdminCleanOrphanThumbs))
	s.mux.HandleFunc("POST /api/admin/db/compact", s.auth.RequireAdmin(s.handleAdminCompactDB))
	s.mux.HandleFunc("GET /api/admin/health", s.auth.RequireAdmin(s.handleAdminHealth))
	s.mux.HandleFunc("POST /api/admin/prune", s.auth.RequireAdmin(s.handleAdminPrune))

	s.mux.HandleFunc("POST /api/admin/tags", s.auth.RequireAdmin(s.handleAdminCreateTag))
	s.mux.HandleFunc("POST /api/admin/tags/merge", s.auth.RequireAdmin(s.handleAdminMergeTags))
	s.mux.HandleFunc("PUT /api/admin/tags/{id}", s.auth.RequireAdmin(s.handleAdminRenameTag))
	s.mux.HandleFunc("DELETE /api/admin/tags/{id}", s.auth.RequireAdmin(s.handleAdminDeleteTag))
	s.mux.HandleFunc("PUT /api/admin/courses/{id}/tags", s.auth.RequireAdmin(s.handleAdminSetCourseTags))
	s.mux.HandleFunc("POST /api/admin/courses/bulk-tags", s.auth.RequireAdmin(s.handleAdminBulkCourseTags))
	s.mux.HandleFunc("PUT /api/admin/videos/{id}/tags", s.auth.RequireAdmin(s.handleAdminSetVideoTags))
	s.mux.HandleFunc("POST /api/admin/videos/bulk-tags", s.auth.RequireAdmin(s.handleAdminBulkVideoTags))

	s.mux.HandleFunc("GET /api/admin/users", s.auth.RequireAdmin(s.handleAdminListUsers))
	s.mux.HandleFunc("POST /api/admin/users", s.auth.RequireAdmin(s.handleAdminCreateUser))
	s.mux.HandleFunc("PUT /api/admin/users/{id}", s.auth.RequireAdmin(s.handleAdminUpdateUser))
	s.mux.HandleFunc("PUT /api/admin/users/{id}/password", s.auth.RequireAdmin(s.handleAdminResetPassword))
	s.mux.HandleFunc("DELETE /api/admin/users/{id}", s.auth.RequireAdmin(s.handleAdminDeleteUser))

	s.mux.HandleFunc("GET /api/admin/chat/stats", s.auth.RequireAdmin(s.handleAdminChatStats))
	s.mux.HandleFunc("DELETE /api/admin/chat/messages/{id}", s.auth.RequireAdmin(s.handleAdminDeleteChatMessage))
	s.mux.HandleFunc("POST /api/admin/chat/flush", s.auth.RequireAdmin(s.handleAdminFlushChat))

	// Embedded Web UI
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	fileServer := http.FileServer(http.FS(sub))
	s.mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusNotFound, "api endpoint not found")
			return
		}
		if r.URL.Path == "/" || strings.HasSuffix(r.URL.Path, ".html") || strings.HasSuffix(r.URL.Path, ".css") || strings.HasSuffix(r.URL.Path, ".js") {
			w.Header().Set("Cache-Control", "no-cache")
		}
		fileServer.ServeHTTP(w, r)
	})
}

// --- JSON Helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2<<20))
	return dec.Decode(dst)
}

func pathID(r *http.Request, key string) (int64, error) {
	raw := r.PathValue(key)
	raw = strings.TrimSuffix(raw, ".vtt")
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("invalid id")
	}
	return id, nil
}

func parseIDList(raw string) []int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	var out []int64
	for _, p := range parts {
		if id, err := strconv.ParseInt(strings.TrimSpace(p), 10, 64); err == nil && id > 0 {
			out = append(out, id)
		}
	}
	return out
}

func mapDBErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, db.ErrUnauthorized):
		writeError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, db.ErrDuplicate):
		writeError(w, http.StatusConflict, "already exists")
	case errors.Is(err, db.ErrMaxUsers):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}
