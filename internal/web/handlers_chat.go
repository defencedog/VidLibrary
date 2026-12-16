package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"vidlibrary/internal/auth"
	"vidlibrary/internal/db"
)

func (s *Server) handleListChatMessages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	beforeID, _ := strconv.ParseInt(q.Get("before_id"), 10, 64)

	msgs, err := s.cdb.ListMessages(limit, beforeID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if msgs == nil {
		msgs = []db.ChatMessage{}
	}
	stats, _ := s.cdb.GetStats()
	writeJSON(w, http.StatusOK, map[string]any{
		"messages": msgs,
		"stats":    stats,
	})
}

func (s *Server) handlePostChatMessage(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var req struct {
		Body    string `json:"body"`
		RefType string `json:"ref_type"` // "", "video", "course"
		RefID   int64  `json:"ref_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}

	refTitle := ""
	switch req.RefType {
	case "video":
		if v, err := s.ldb.GetVideo(req.RefID, u.ID); err == nil {
			refTitle = v.Title
			if v.CourseName != "" {
				refTitle = v.CourseName + " — " + v.Title
			}
		} else {
			req.RefType = ""
			req.RefID = 0
		}
	case "course":
		if c, err := s.ldb.GetCourse(req.RefID, u.ID); err == nil {
			refTitle = c.Name
		} else {
			req.RefType = ""
			req.RefID = 0
		}
	default:
		req.RefType = ""
		req.RefID = 0
	}

	msg, err := s.cdb.PostMessage(db.ChatMessage{
		UserID:      u.ID,
		Username:    u.Username,
		DisplayName: u.DisplayName,
		UserRole:    u.Role,
		Body:        req.Body,
		RefType:     req.RefType,
		RefID:       req.RefID,
		RefTitle:    refTitle,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.chatHub.broadcast(ChatEvent{Type: "message", Message: msg})
	writeJSON(w, http.StatusCreated, map[string]any{"message": msg})
}

func (s *Server) handleChatEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := s.chatHub.subscribe()
	defer s.chatHub.unsubscribe(ch)

	fmt.Fprintf(w, ": connected\n\n")
	flusher.Flush()

	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			fmt.Fprintf(w, ": ping\n\n")
			flusher.Flush()
		case ev, open := <-ch:
			if !open {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		}
	}
}
