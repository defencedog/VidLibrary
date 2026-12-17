package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"vidlibrary/internal/auth"
	"vidlibrary/internal/db"
)

func (s *Server) handleAdminFS(w http.ResponseWriter, r *http.Request) {
	resp, err := listHostDirs(r.URL.Query().Get("path"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleAdminListRoots(w http.ResponseWriter, r *http.Request) {
	roots, err := s.ldb.ListLibraryRoots()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if roots == nil {
		roots = []db.LibraryRoot{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"roots": roots})
}

func (s *Server) handleAdminAddRoot(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path     string `json:"path"`
		Label    string `json:"label"`
		ScanMode string `json:"scan_mode"`
		AutoScan bool   `json:"auto_scan"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(req.Path) == "" {
		writeError(w, http.StatusBadRequest, "directory path is required")
		return
	}
	root, err := s.ldb.AddLibraryRoot(req.Path, req.Label, req.ScanMode)
	if err != nil {
		mapDBErr(w, err)
		return
	}
	if req.AutoScan {
		_ = s.scanner.StartScan(root.ID)
	}
	writeJSON(w, http.StatusCreated, map[string]any{"root": root})
}

func (s *Server) handleAdminUpdateRoot(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Label    string `json:"label"`
		ScanMode string `json:"scan_mode"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.ldb.UpdateLibraryRoot(id, req.Label, req.ScanMode); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminDeleteRoot(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.ldb.DeleteLibraryRoot(id); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminListFolders(w http.ResponseWriter, r *http.Request) {
	rootID, _ := strconv.ParseInt(r.URL.Query().Get("root_id"), 10, 64)
	folders, err := s.ldb.ListFolders(rootID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if folders == nil {
		folders = []db.FolderEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"folders": folders})
}

func (s *Server) handleAdminSetFolderMode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RootID        int64  `json:"root_id"`
		FolderRelPath string `json:"folder_rel_path"`
		Mode          string `json:"mode"` // "course" or "uncategorised"
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.ldb.SetFolderOverride(req.RootID, req.FolderRelPath, req.Mode); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminStartScan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RootID int64 `json:"root_id"`
	}
	_ = decodeJSON(r, &req)
	if err := s.scanner.StartScan(req.RootID); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"status": s.scanner.Status()})
}

func (s *Server) handleAdminCancelScan(w http.ResponseWriter, r *http.Request) {
	s.scanner.Cancel()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminScanEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := s.scanner.Subscribe()
	defer s.scanner.Unsubscribe(ch)

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			fmt.Fprintf(w, ": ping\n\n")
			flusher.Flush()
		case st, open := <-ch:
			if !open {
				return
			}
			b, err := json.Marshal(st)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		}
	}
}

func (s *Server) handleAdminThumbBatch(w http.ResponseWriter, r *http.Request) {
	if err := s.scanner.StartThumbBatch(); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"status": s.scanner.Status()})
}

func (s *Server) handleAdminPrune(w http.ResponseWriter, r *http.Request) {
	n, err := s.ldb.PruneMissing()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	removedThumbs, reclaimedBytes, _ := s.ldb.CleanOrphanThumbs(s.cfg.ThumbsDir())
	writeJSON(w, http.StatusOK, map[string]any{
		"pruned":                n,
		"orphan_thumbs_removed": removedThumbs,
		"reclaimed_bytes":       reclaimedBytes,
	})
}

func (s *Server) handleAdminCleanOrphanThumbs(w http.ResponseWriter, r *http.Request) {
	removed, reclaimedBytes, err := s.ldb.CleanOrphanThumbs(s.cfg.ThumbsDir())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"removed":         removed,
		"reclaimed_bytes": reclaimedBytes,
	})
}

func (s *Server) handleAdminCompactDB(w http.ResponseWriter, r *http.Request) {
	if st := s.scanner.Status(); st.Running {
		writeError(w, http.StatusConflict, "cannot compact database while a scan or thumbnail job is running")
		return
	}
	before, after, err := s.ldb.Compact()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	saved := before - after
	if saved < 0 {
		saved = 0
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"before_bytes": before,
		"after_bytes":  after,
		"saved_bytes":  saved,
	})
}

func (s *Server) handleAdminHealth(w http.ResponseWriter, r *http.Request) {
	h, err := s.ldb.GetHealthDiagnostics(s.cfg.ThumbsDir(), s.cfg.ChatDBPath())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"health": h})
}

// --- Flat Tag Management (Admin Only) ---

func (s *Server) handleAdminCreateTag(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	tag, err := s.ldb.CreateTag(req.Name)
	if err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"tag": tag})
}

func (s *Server) handleAdminRenameTag(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := s.ldb.RenameTag(id, req.Name); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminDeleteTag(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.ldb.DeleteTag(id); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminMergeTags(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SourceTagID int64 `json:"source_tag_id"`
		TargetTagID int64 `json:"target_tag_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	coursesMoved, videosMoved, err := s.ldb.MergeTags(req.SourceTagID, req.TargetTagID)
	if err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"courses_moved": coursesMoved,
		"videos_moved":  videosMoved,
	})
}

func (s *Server) handleAdminSetCourseTags(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		TagIDs   []int64  `json:"tag_ids"`
		TagNames []string `json:"tag_names"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	ids, err := s.resolveTagIDs(req.TagIDs, req.TagNames)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.ldb.SetCourseTags(id, ids); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminBulkCourseTags(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CourseIDs    []int64  `json:"course_ids"`
		AddTagIDs    []int64  `json:"add_tag_ids"`
		AddTagNames  []string `json:"add_tag_names"`
		RemoveTagIDs []int64  `json:"remove_tag_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	addIDs, err := s.resolveTagIDs(req.AddTagIDs, req.AddTagNames)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.ldb.BulkModifyCourseTags(req.CourseIDs, addIDs, req.RemoveTagIDs); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminSetVideoTags(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		TagIDs   []int64  `json:"tag_ids"`
		TagNames []string `json:"tag_names"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	ids, err := s.resolveTagIDs(req.TagIDs, req.TagNames)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.ldb.SetVideoTags(id, ids); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminBulkVideoTags(w http.ResponseWriter, r *http.Request) {
	var req struct {
		VideoIDs     []int64  `json:"video_ids"`
		AddTagIDs    []int64  `json:"add_tag_ids"`
		AddTagNames  []string `json:"add_tag_names"`
		RemoveTagIDs []int64  `json:"remove_tag_ids"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	addIDs, err := s.resolveTagIDs(req.AddTagIDs, req.AddTagNames)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.ldb.BulkModifyVideoTags(req.VideoIDs, addIDs, req.RemoveTagIDs); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) resolveTagIDs(existingIDs []int64, names []string) ([]int64, error) {
	seen := make(map[int64]struct{})
	var out []int64
	for _, id := range existingIDs {
		if id > 0 {
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				out = append(out, id)
			}
		}
	}
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		t, err := s.ldb.CreateTag(n)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[t.ID]; !ok {
			seen[t.ID] = struct{}{}
			out = append(out, t.ID)
		}
	}
	return out, nil
}

// --- User Management (Admin Only, Max 5 Users) ---

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.ldb.ListUsers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users, "max_users": db.MaxUsers})
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
		Role        string `json:"role"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Role == "" {
		req.Role = "viewer"
	}
	if len(strings.TrimSpace(req.Username)) < 2 {
		writeError(w, http.StatusBadRequest, "username must be at least 2 characters")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	u, err := s.ldb.CreateUser(req.Username, req.DisplayName, hash, req.Role)
	if err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cur := auth.UserFromContext(r.Context())
	var req struct {
		DisplayName string `json:"display_name"`
		Active      bool   `json:"active"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if cur.ID == id && !req.Active {
		writeError(w, http.StatusBadRequest, "cannot disable your own admin account")
		return
	}
	if err := s.ldb.UpdateUserStatus(id, req.DisplayName, req.Active); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminResetPassword(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.ldb.UpdateUserPassword(id, hash); err != nil {
		mapDBErr(w, err)
		return
	}
	// Force re-login on reset
	_ = s.ldb.DeleteUserSessions(id)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cur := auth.UserFromContext(r.Context())
	if cur.ID == id {
		writeError(w, http.StatusBadRequest, "cannot delete your own account")
		return
	}
	if err := s.ldb.DeleteUser(id); err != nil {
		mapDBErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Chat Moderation & DB Flush (Admin Only) ---

func (s *Server) handleAdminChatStats(w http.ResponseWriter, r *http.Request) {
	stats, err := s.cdb.GetStats()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stats": stats})
}

func (s *Server) handleAdminDeleteChatMessage(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.cdb.DeleteMessage(id); err != nil {
		mapDBErr(w, err)
		return
	}
	s.chatHub.broadcast(ChatEvent{Type: "delete", MessageID: id})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminFlushChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode  string `json:"mode"`  // "older_than_days", "keep_latest", "clear_all"
		Value int    `json:"value"` // N days or N messages
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	var deleted int64
	var err error
	switch req.Mode {
	case "older_than_days":
		if req.Value <= 0 {
			writeError(w, http.StatusBadRequest, "days must be > 0")
			return
		}
		deleted, err = s.cdb.FlushOlderThanDays(req.Value)
	case "keep_latest":
		if req.Value < 0 {
			writeError(w, http.StatusBadRequest, "keep count must be >= 0")
			return
		}
		deleted, err = s.cdb.FlushKeepLatest(req.Value)
	case "clear_all":
		deleted, err = s.cdb.FlushAll()
	default:
		writeError(w, http.StatusBadRequest, "invalid flush mode")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.chatHub.broadcast(ChatEvent{Type: "flush"})
	stats, _ := s.cdb.GetStats()
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted, "stats": stats})
}
