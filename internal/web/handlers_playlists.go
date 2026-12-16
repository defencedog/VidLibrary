package web

import (
	"net/http"

	"vidlibrary/internal/auth"
	"vidlibrary/internal/db"
)

func (s *Server) handleListPlaylists(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	pls, err := s.ldb.ListPlaylists(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if pls == nil {
		pls = []db.Playlist{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"playlists": pls})
}

func (s *Server) handleCreatePlaylist(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		IsPublic    bool   `json:"is_public"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	pl, err := s.ldb.CreatePlaylist(u.ID, req.Name, req.Description, req.IsPublic)
	if err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"playlist": pl})
}

func (s *Server) handleGetPlaylist(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	pl, err := s.ldb.GetPlaylist(id, u.ID)
	if err != nil {
		mapDBErr(w, err)
		return
	}
	items, err := s.ldb.ListPlaylistItems(id, u.ID)
	if err != nil {
		mapDBErr(w, err)
		return
	}
	if items == nil {
		items = []db.PlaylistItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"playlist": pl, "items": items})
}

func (s *Server) handleUpdatePlaylist(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		IsPublic    bool   `json:"is_public"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.ldb.UpdatePlaylist(id, u.ID, req.Name, req.Description, req.IsPublic); err != nil {
		mapDBErr(w, err)
		return
	}
	pl, _ := s.ldb.GetPlaylist(id, u.ID)
	writeJSON(w, http.StatusOK, map[string]any{"playlist": pl})
}

func (s *Server) handleDeletePlaylist(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.ldb.DeletePlaylist(id, u.ID); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAddPlaylistItem(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		VideoID int64 `json:"video_id"`
	}
	if err := decodeJSON(r, &req); err != nil || req.VideoID <= 0 {
		writeError(w, http.StatusBadRequest, "valid video_id required")
		return
	}
	if err := s.ldb.AddPlaylistItem(id, u.ID, req.VideoID); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRemovePlaylistItem(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	vidID, err := pathID(r, "videoId")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.ldb.RemovePlaylistItem(id, u.ID, vidID); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleReorderPlaylist(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		VideoIDs []int64 `json:"video_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.ldb.ReorderPlaylistItems(id, u.ID, req.VideoIDs); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
