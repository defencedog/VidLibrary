package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// ChatDB wraps the dedicated chat.db SQLite database so admin can flush/vacuum old chat messages independently.
type ChatDB struct {
	SQL  *sql.DB
	Path string
}

type ChatMessage struct {
	ID          int64  `json:"id"`
	UserID      int64  `json:"user_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	UserRole    string `json:"user_role"` // "admin" or "viewer"
	Body        string `json:"body"`
	RefType     string `json:"ref_type,omitempty"`  // "", "video", "course"
	RefID       int64  `json:"ref_id,omitempty"`
	RefTitle    string `json:"ref_title,omitempty"`
	CreatedAt   int64  `json:"created_at"`
}

type ChatStats struct {
	MessageCount int   `json:"message_count"`
	OldestAt     int64 `json:"oldest_at"`
	NewestAt     int64 `json:"newest_at"`
	DBSizeBytes  int64 `json:"db_size_bytes"`
}

func OpenChatDB(path string) (*ChatDB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create chat db dir: %w", err)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)", filepath.ToSlash(path))
	sqldb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open chat.db: %w", err)
	}
	sqldb.SetMaxOpenConns(1)
	sqldb.SetMaxIdleConns(1)

	if err := sqldb.Ping(); err != nil {
		sqldb.Close()
		return nil, fmt.Errorf("ping chat.db: %w", err)
	}

	cdb := &ChatDB{SQL: sqldb, Path: path}
	if err := cdb.migrate(); err != nil {
		sqldb.Close()
		return nil, fmt.Errorf("migrate chat.db: %w", err)
	}
	return cdb, nil
}

func (c *ChatDB) Close() error {
	if c == nil || c.SQL == nil {
		return nil
	}
	return c.SQL.Close()
}

func (c *ChatDB) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS messages (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id      INTEGER NOT NULL,
	username     TEXT NOT NULL,
	display_name TEXT NOT NULL,
	user_role    TEXT NOT NULL CHECK (user_role IN ('admin', 'viewer')),
	body         TEXT NOT NULL,
	ref_type     TEXT NOT NULL DEFAULT '',
	ref_id       INTEGER NOT NULL DEFAULT 0,
	ref_title    TEXT NOT NULL DEFAULT '',
	created_at   INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_chat_created ON messages(created_at DESC, id DESC);
`
	_, err := c.SQL.Exec(schema)
	return err
}

func (c *ChatDB) PostMessage(msg ChatMessage) (*ChatMessage, error) {
	msg.Body = strings.TrimSpace(msg.Body)
	if msg.Body == "" && msg.RefType == "" {
		return nil, fmt.Errorf("message body cannot be empty")
	}
	if len(msg.Body) > 4000 {
		msg.Body = msg.Body[:4000]
	}
	if msg.RefType != "" && msg.RefType != "video" && msg.RefType != "course" {
		msg.RefType = ""
		msg.RefID = 0
		msg.RefTitle = ""
	}
	if msg.CreatedAt == 0 {
		msg.CreatedAt = time.Now().Unix()
	}
	res, err := c.SQL.Exec(
		`INSERT INTO messages (user_id, username, display_name, user_role, body, ref_type, ref_id, ref_title, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		msg.UserID, msg.Username, msg.DisplayName, msg.UserRole, msg.Body, msg.RefType, msg.RefID, msg.RefTitle, msg.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	msg.ID, _ = res.LastInsertId()
	return &msg, nil
}

// ListMessages returns messages in chronological order (oldest first), paginated backward via beforeID.
func (c *ChatDB) ListMessages(limit int, beforeID int64) ([]ChatMessage, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	var rows *sql.Rows
	var err error
	if beforeID > 0 {
		rows, err = c.SQL.Query(`
			SELECT id, user_id, username, display_name, user_role, body, ref_type, ref_id, ref_title, created_at
			FROM messages
			WHERE id < ?
			ORDER BY id DESC
			LIMIT ?`, beforeID, limit)
	} else {
		rows, err = c.SQL.Query(`
			SELECT id, user_id, username, display_name, user_role, body, ref_type, ref_id, ref_title, created_at
			FROM messages
			ORDER BY id DESC
			LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var desc []ChatMessage
	for rows.Next() {
		var m ChatMessage
		if err := rows.Scan(&m.ID, &m.UserID, &m.Username, &m.DisplayName, &m.UserRole, &m.Body, &m.RefType, &m.RefID, &m.RefTitle, &m.CreatedAt); err != nil {
			return nil, err
		}
		desc = append(desc, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Reverse to chronological order.
	for i, j := 0, len(desc)-1; i < j; i, j = i+1, j-1 {
		desc[i], desc[j] = desc[j], desc[i]
	}
	return desc, nil
}

func (c *ChatDB) DeleteMessage(id int64) error {
	res, err := c.SQL.Exec(`DELETE FROM messages WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (c *ChatDB) FlushOlderThanDays(days int) (int64, error) {
	if days < 1 {
		days = 1
	}
	cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour).Unix()
	res, err := c.SQL.Exec(`DELETE FROM messages WHERE created_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	_, _ = c.SQL.Exec(`VACUUM`)
	return n, nil
}

func (c *ChatDB) FlushKeepLatest(keep int) (int64, error) {
	if keep < 0 {
		keep = 0
	}
	res, err := c.SQL.Exec(`DELETE FROM messages WHERE id NOT IN (SELECT id FROM messages ORDER BY id DESC LIMIT ?)`, keep)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	_, _ = c.SQL.Exec(`VACUUM`)
	return n, nil
}

func (c *ChatDB) FlushAll() (int64, error) {
	res, err := c.SQL.Exec(`DELETE FROM messages`)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	_, _ = c.SQL.Exec(`VACUUM`)
	return n, nil
}

func (c *ChatDB) GetStats() (ChatStats, error) {
	var s ChatStats
	var oldest, newest sql.NullInt64
	if err := c.SQL.QueryRow(`SELECT COUNT(*), MIN(created_at), MAX(created_at) FROM messages`).Scan(&s.MessageCount, &oldest, &newest); err != nil {
		return s, err
	}
	if oldest.Valid {
		s.OldestAt = oldest.Int64
	}
	if newest.Valid {
		s.NewestAt = newest.Int64
	}
	if fi, err := os.Stat(c.Path); err == nil {
		s.DBSizeBytes = fi.Size()
	}
	return s, nil
}
