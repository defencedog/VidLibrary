package web

import (
	"net/http"
	"strings"

	"vidlibrary/internal/auth"
	"vidlibrary/internal/config"
	"vidlibrary/internal/db"
)

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	cnt, err := s.ldb.CountUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	u := s.auth.CurrentUser(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"needs_setup": cnt == 0,
		"user":        u,
		"version":     config.Version,
		"max_users":   db.MaxUsers,
	})
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	cnt, err := s.ldb.CountUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if cnt > 0 {
		writeError(w, http.StatusForbidden, "initial admin account already exists")
		return
	}
	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if len(req.Username) < 2 {
		writeError(w, http.StatusBadRequest, "username must be at least 2 characters")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	u, err := s.ldb.CreateUser(req.Username, req.DisplayName, hash, "admin")
	if err != nil {
		mapDBErr(w, err)
		return
	}
	if err := s.auth.CreateSession(w, u.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	u, err := s.auth.Authenticate(req.Username, req.Password)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err := s.auth.CreateSession(w, u.ID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	s.auth.ClearSession(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	stats, _ := s.ldb.GetStats()
	roots, _ := s.ldb.ListLibraryRoots()
	tags, _ := s.ldb.ListTags()
	chatStats, _ := s.cdb.GetStats()
	if roots == nil {
		roots = []db.LibraryRoot{}
	}
	if tags == nil {
		tags = []db.Tag{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":        u,
		"version":     config.Version,
		"max_users":   db.MaxUsers,
		"stats":       stats,
		"roots":       roots,
		"tags":        tags,
		"scan_status": s.scanner.Status(),
		"chat_stats":  chatStats,
	})
}
