package db

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const MaxUsers = 5

var (
	ErrNotFound     = errors.New("not found")
	ErrMaxUsers     = errors.New("maximum user limit (5) reached")
	ErrDuplicate    = errors.New("already exists")
	ErrUnauthorized = errors.New("forbidden")
)

// LibraryDB wraps the main library.db SQLite database.
type LibraryDB struct {
	SQL  *sql.DB
	Path string
}

// OpenLibraryDB initializes library.db with WAL mode and schema migrations.
func OpenLibraryDB(path string) (*LibraryDB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create db dir: %w", err)
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)", filepath.ToSlash(path))
	sqldb, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open library.db: %w", err)
	}
	// Single connection serializes writes cleanly and eliminates SQLITE_BUSY during heavy scans.
	sqldb.SetMaxOpenConns(1)
	sqldb.SetMaxIdleConns(1)

	if err := sqldb.Ping(); err != nil {
		sqldb.Close()
		return nil, fmt.Errorf("ping library.db: %w", err)
	}

	ldb := &LibraryDB{SQL: sqldb, Path: path}
	if err := ldb.migrate(); err != nil {
		sqldb.Close()
		return nil, fmt.Errorf("migrate library.db: %w", err)
	}
	return ldb, nil
}

func (d *LibraryDB) Close() error {
	if d == nil || d.SQL == nil {
		return nil
	}
	return d.SQL.Close()
}

func (d *LibraryDB) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS users (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
	display_name  TEXT NOT NULL,
	password_hash TEXT NOT NULL,
	role          TEXT NOT NULL CHECK (role IN ('admin', 'viewer')),
	active        INTEGER NOT NULL DEFAULT 1,
	created_at    INTEGER NOT NULL,
	last_login_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS sessions (
	token_hash TEXT PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires_at INTEGER NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_sessions_exp  ON sessions(expires_at);

CREATE TABLE IF NOT EXISTS library_roots (
	id           INTEGER PRIMARY KEY AUTOINCREMENT,
	path         TEXT NOT NULL UNIQUE,
	label        TEXT NOT NULL,
	scan_mode    TEXT NOT NULL CHECK (scan_mode IN ('courses', 'uncategorised')),
	enabled      INTEGER NOT NULL DEFAULT 1,
	last_scan_at INTEGER NOT NULL DEFAULT 0,
	created_at   INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS folder_overrides (
	id              INTEGER PRIMARY KEY AUTOINCREMENT,
	root_id         INTEGER NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,
	folder_rel_path TEXT NOT NULL,
	mode            TEXT NOT NULL CHECK (mode IN ('course', 'uncategorised')),
	UNIQUE(root_id, folder_rel_path)
);

CREATE TABLE IF NOT EXISTS courses (
	id                 INTEGER PRIMARY KEY AUTOINCREMENT,
	root_id            INTEGER NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,
	name               TEXT NOT NULL,
	dir_path           TEXT NOT NULL UNIQUE,
	rel_path           TEXT NOT NULL,
	description        TEXT NOT NULL DEFAULT '',
	cover_video_id     INTEGER NOT NULL DEFAULT 0,
	video_count        INTEGER NOT NULL DEFAULT 0,
	artifact_count     INTEGER NOT NULL DEFAULT 0,
	total_duration_sec REAL NOT NULL DEFAULT 0,
	missing_flag       INTEGER NOT NULL DEFAULT 0,
	created_at         INTEGER NOT NULL,
	updated_at         INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_courses_root ON courses(root_id);

CREATE TABLE IF NOT EXISTS videos (
	id               INTEGER PRIMARY KEY AUTOINCREMENT,
	root_id          INTEGER NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,
	course_id        INTEGER REFERENCES courses(id) ON DELETE SET NULL,
	folder_rel_path  TEXT NOT NULL DEFAULT '',
	section_name     TEXT NOT NULL DEFAULT '',
	section_sort_key TEXT NOT NULL DEFAULT '',
	title            TEXT NOT NULL,
	title_sort_key   TEXT NOT NULL,
	filename         TEXT NOT NULL,
	file_path        TEXT NOT NULL UNIQUE,
	rel_path         TEXT NOT NULL,
	ext              TEXT NOT NULL,
	size_bytes       INTEGER NOT NULL DEFAULT 0,
	mtime_unix       INTEGER NOT NULL DEFAULT 0,
	duration_sec     REAL NOT NULL DEFAULT 0,
	width            INTEGER NOT NULL DEFAULT 0,
	height           INTEGER NOT NULL DEFAULT 0,
	video_codec      TEXT NOT NULL DEFAULT '',
	audio_codec      TEXT NOT NULL DEFAULT '',
	playback_mode    TEXT NOT NULL DEFAULT 'direct',
	audio_needs_aac  INTEGER NOT NULL DEFAULT 0,
	probed           INTEGER NOT NULL DEFAULT 0,
	thumb_ready      INTEGER NOT NULL DEFAULT 0,
	missing_flag     INTEGER NOT NULL DEFAULT 0,
	added_at         INTEGER NOT NULL,
	updated_at       INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_videos_root   ON videos(root_id);
CREATE INDEX IF NOT EXISTS idx_videos_course ON videos(course_id, section_sort_key, title_sort_key);
CREATE INDEX IF NOT EXISTS idx_videos_folder ON videos(root_id, folder_rel_path);
CREATE INDEX IF NOT EXISTS idx_videos_probed ON videos(probed, missing_flag);

CREATE TABLE IF NOT EXISTS subtitles (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	video_id   INTEGER NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
	file_path  TEXT NOT NULL UNIQUE,
	format     TEXT NOT NULL CHECK (format IN ('vtt', 'srt')),
	lang_code  TEXT NOT NULL DEFAULT 'und',
	label      TEXT NOT NULL DEFAULT 'Subtitles',
	is_default INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_subtitles_video ON subtitles(video_id);

CREATE TABLE IF NOT EXISTS artifacts (
	id               INTEGER PRIMARY KEY AUTOINCREMENT,
	root_id          INTEGER NOT NULL REFERENCES library_roots(id) ON DELETE CASCADE,
	course_id        INTEGER REFERENCES courses(id) ON DELETE SET NULL,
	folder_rel_path  TEXT NOT NULL DEFAULT '',
	section_name     TEXT NOT NULL DEFAULT '',
	section_sort_key TEXT NOT NULL DEFAULT '',
	filename         TEXT NOT NULL,
	title_sort_key   TEXT NOT NULL,
	file_path        TEXT NOT NULL UNIQUE,
	rel_path         TEXT NOT NULL,
	ext              TEXT NOT NULL,
	kind             TEXT NOT NULL CHECK (kind IN ('pdf', 'audio', 'doc', 'archive', 'other')),
	size_bytes       INTEGER NOT NULL DEFAULT 0,
	mtime_unix       INTEGER NOT NULL DEFAULT 0,
	missing_flag     INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_artifacts_course ON artifacts(course_id, section_sort_key, title_sort_key);
CREATE INDEX IF NOT EXISTS idx_artifacts_folder ON artifacts(root_id, folder_rel_path);

CREATE TABLE IF NOT EXISTS tags (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	name       TEXT NOT NULL UNIQUE COLLATE NOCASE,
	slug       TEXT NOT NULL UNIQUE,
	created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS course_tags (
	course_id INTEGER NOT NULL REFERENCES courses(id) ON DELETE CASCADE,
	tag_id    INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
	PRIMARY KEY (course_id, tag_id)
);
CREATE INDEX IF NOT EXISTS idx_course_tags_tag ON course_tags(tag_id);

CREATE TABLE IF NOT EXISTS video_tags (
	video_id INTEGER NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
	tag_id   INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
	PRIMARY KEY (video_id, tag_id)
);
CREATE INDEX IF NOT EXISTS idx_video_tags_tag ON video_tags(tag_id);

CREATE TABLE IF NOT EXISTS playlists (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	owner_user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name          TEXT NOT NULL,
	description   TEXT NOT NULL DEFAULT '',
	is_public     INTEGER NOT NULL DEFAULT 0,
	created_at    INTEGER NOT NULL,
	updated_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_playlists_owner ON playlists(owner_user_id);

CREATE TABLE IF NOT EXISTS playlist_items (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	playlist_id INTEGER NOT NULL REFERENCES playlists(id) ON DELETE CASCADE,
	video_id    INTEGER NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
	position    INTEGER NOT NULL,
	added_at    INTEGER NOT NULL,
	UNIQUE(playlist_id, video_id)
);
CREATE INDEX IF NOT EXISTS idx_playlist_items_pos ON playlist_items(playlist_id, position);

CREATE TABLE IF NOT EXISTS watch_progress (
	user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	video_id     INTEGER NOT NULL REFERENCES videos(id) ON DELETE CASCADE,
	position_sec REAL NOT NULL DEFAULT 0,
	duration_sec REAL NOT NULL DEFAULT 0,
	completed    INTEGER NOT NULL DEFAULT 0,
	updated_at   INTEGER NOT NULL,
	PRIMARY KEY (user_id, video_id)
);
CREATE INDEX IF NOT EXISTS idx_watch_progress_user ON watch_progress(user_id, updated_at DESC);
`
	_, err := d.SQL.Exec(schema)
	return err
}

// --- Models ---

type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	DisplayName  string `json:"display_name"`
	PasswordHash string `json:"-"`
	Role         string `json:"role"`
	Active       bool   `json:"active"`
	CreatedAt    int64  `json:"created_at"`
	LastLoginAt  int64  `json:"last_login_at"`
}

type LibraryRoot struct {
	ID         int64  `json:"id"`
	Path       string `json:"path"`
	Label      string `json:"label"`
	ScanMode   string `json:"scan_mode"`
	Enabled    bool   `json:"enabled"`
	LastScanAt int64  `json:"last_scan_at"`
	CreatedAt  int64  `json:"created_at"`
	CourseCnt  int    `json:"course_count"`
	VideoCnt   int    `json:"video_count"`
}

type Tag struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	CourseCount int    `json:"course_count"`
	VideoCount  int    `json:"video_count"`
	CreatedAt   int64  `json:"created_at"`
}

type Course struct {
	ID               int64   `json:"id"`
	RootID           int64   `json:"root_id"`
	RootLabel        string  `json:"root_label,omitempty"`
	Name             string  `json:"name"`
	DirPath          string  `json:"dir_path"`
	RelPath          string  `json:"rel_path"`
	Description      string  `json:"description"`
	CoverVideoID     int64   `json:"cover_video_id"`
	VideoCount       int     `json:"video_count"`
	ArtifactCount    int     `json:"artifact_count"`
	TotalDurationSec float64 `json:"total_duration_sec"`
	CompletedCount   int     `json:"completed_count"`
	MissingFlag      bool    `json:"missing_flag"`
	Tags             []Tag   `json:"tags"`
	CreatedAt        int64   `json:"created_at"`
	UpdatedAt        int64   `json:"updated_at"`
}

type Subtitle struct {
	ID        int64  `json:"id"`
	VideoID   int64  `json:"video_id"`
	FilePath  string `json:"-"`
	Format    string `json:"format"`
	LangCode  string `json:"lang_code"`
	Label     string `json:"label"`
	IsDefault bool   `json:"is_default"`
}

type Artifact struct {
	ID            int64  `json:"id"`
	RootID        int64  `json:"root_id"`
	CourseID      *int64 `json:"course_id,omitempty"`
	FolderRelPath string `json:"folder_rel_path,omitempty"`
	SectionName   string `json:"section_name"`
	Filename      string `json:"filename"`
	FilePath      string `json:"-"`
	RelPath       string `json:"rel_path"`
	Ext           string `json:"ext"`
	Kind          string `json:"kind"`
	SizeBytes     int64  `json:"size_bytes"`
	CanInline     bool   `json:"can_inline"`
}

type Video struct {
	ID            int64      `json:"id"`
	RootID        int64      `json:"root_id"`
	CourseID      *int64     `json:"course_id,omitempty"`
	CourseName    string     `json:"course_name,omitempty"`
	FolderRelPath string     `json:"folder_rel_path,omitempty"`
	SectionName   string     `json:"section_name"`
	Title         string     `json:"title"`
	Filename      string     `json:"filename"`
	FilePath      string     `json:"-"`
	RelPath       string     `json:"rel_path"`
	Ext           string     `json:"ext"`
	SizeBytes     int64      `json:"size_bytes"`
	MtimeUnix     int64      `json:"mtime_unix"`
	DurationSec   float64    `json:"duration_sec"`
	Width         int        `json:"width"`
	Height        int        `json:"height"`
	VideoCodec    string     `json:"video_codec"`
	AudioCodec    string     `json:"audio_codec"`
	PlaybackMode  string     `json:"playback_mode"`
	AudioNeedsAAC bool       `json:"audio_needs_aac"`
	Probed        bool       `json:"probed"`
	ThumbReady    bool       `json:"thumb_ready"`
	MissingFlag   bool       `json:"missing_flag"`
	SubtitleCount int        `json:"subtitle_count"`
	Subtitles     []Subtitle `json:"subtitles,omitempty"`
	Tags          []Tag      `json:"tags,omitempty"`
	CourseTags    []Tag      `json:"course_tags,omitempty"`
	ProgressSec   float64    `json:"progress_sec"`
	Completed     bool       `json:"completed"`
	AddedAt       int64      `json:"added_at"`
}

type Playlist struct {
	ID            int64  `json:"id"`
	OwnerUserID   int64  `json:"owner_user_id"`
	OwnerName     string `json:"owner_name"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	IsPublic      bool   `json:"is_public"`
	ItemCount     int    `json:"item_count"`
	TotalDuration float64 `json:"total_duration_sec"`
	CoverVideoID  int64  `json:"cover_video_id"`
	CanEdit       bool   `json:"can_edit"`
	CreatedAt     int64  `json:"created_at"`
	UpdatedAt     int64  `json:"updated_at"`
}

type PlaylistItem struct {
	ID       int64 `json:"id"`
	Position int   `json:"position"`
	Video    Video `json:"video"`
}

type FolderEntry struct {
	RootID        int64  `json:"root_id"`
	RootLabel     string `json:"root_label"`
	RootScanMode  string `json:"root_scan_mode"`
	FolderRelPath string `json:"folder_rel_path"`
	EffectiveMode string `json:"effective_mode"` // "course" or "uncategorised"
	VideoCount    int    `json:"video_count"`
	ArtifactCount int    `json:"artifact_count"`
	CourseID      *int64 `json:"course_id,omitempty"`
}

// --- Helpers ---

func Slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return fmt.Sprintf("tag-%d", time.Now().UnixNano())
	}
	return res
}

func isUniqueErr(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "unique constraint") || strings.Contains(s, "constraint failed")
}

// --- User & Session Methods ---

func (d *LibraryDB) CountUsers() (int, error) {
	var n int
	err := d.SQL.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (d *LibraryDB) CreateUser(username, displayName, passwordHash, role string) (*User, error) {
	username = strings.TrimSpace(username)
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		displayName = username
	}
	if role != "admin" && role != "viewer" {
		return nil, fmt.Errorf("invalid role %q", role)
	}
	cnt, err := d.CountUsers()
	if err != nil {
		return nil, err
	}
	if cnt >= MaxUsers {
		return nil, ErrMaxUsers
	}
	now := time.Now().Unix()
	res, err := d.SQL.Exec(
		`INSERT INTO users (username, display_name, password_hash, role, active, created_at) VALUES (?, ?, ?, ?, 1, ?)`,
		username, displayName, passwordHash, role, now,
	)
	if err != nil {
		if isUniqueErr(err) {
			return nil, ErrDuplicate
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &User{
		ID:           id,
		Username:     username,
		DisplayName:  displayName,
		PasswordHash: passwordHash,
		Role:         role,
		Active:       true,
		CreatedAt:    now,
	}, nil
}

func (d *LibraryDB) GetUserByUsername(username string) (*User, error) {
	var u User
	var active int
	err := d.SQL.QueryRow(
		`SELECT id, username, display_name, password_hash, role, active, created_at, last_login_at FROM users WHERE username = ?`,
		strings.TrimSpace(username),
	).Scan(&u.ID, &u.Username, &u.DisplayName, &u.PasswordHash, &u.Role, &active, &u.CreatedAt, &u.LastLoginAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.Active = active != 0
	return &u, nil
}

func (d *LibraryDB) GetUserByID(id int64) (*User, error) {
	var u User
	var active int
	err := d.SQL.QueryRow(
		`SELECT id, username, display_name, password_hash, role, active, created_at, last_login_at FROM users WHERE id = ?`,
		id,
	).Scan(&u.ID, &u.Username, &u.DisplayName, &u.PasswordHash, &u.Role, &active, &u.CreatedAt, &u.LastLoginAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.Active = active != 0
	return &u, nil
}

func (d *LibraryDB) ListUsers() ([]User, error) {
	rows, err := d.SQL.Query(`SELECT id, username, display_name, role, active, created_at, last_login_at FROM users ORDER BY CASE role WHEN 'admin' THEN 0 ELSE 1 END, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		var active int
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &active, &u.CreatedAt, &u.LastLoginAt); err != nil {
			return nil, err
		}
		u.Active = active != 0
		out = append(out, u)
	}
	return out, rows.Err()
}

func (d *LibraryDB) UpdateUserLogin(id int64) error {
	_, err := d.SQL.Exec(`UPDATE users SET last_login_at = ? WHERE id = ?`, time.Now().Unix(), id)
	return err
}

func (d *LibraryDB) UpdateUserPassword(id int64, hash string) error {
	res, err := d.SQL.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, hash, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *LibraryDB) UpdateUserStatus(id int64, displayName string, active bool) error {
	act := 0
	if active {
		act = 1
	}
	res, err := d.SQL.Exec(`UPDATE users SET display_name = COALESCE(NULLIF(?, ''), display_name), active = ? WHERE id = ?`, strings.TrimSpace(displayName), act, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if !active {
		_, _ = d.SQL.Exec(`DELETE FROM sessions WHERE user_id = ?`, id)
	}
	return nil
}

func (d *LibraryDB) DeleteUser(id int64) error {
	// Prevent deleting the last admin
	var role string
	if err := d.SQL.QueryRow(`SELECT role FROM users WHERE id = ?`, id).Scan(&role); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if role == "admin" {
		var adminCount int
		_ = d.SQL.QueryRow(`SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&adminCount)
		if adminCount <= 1 {
			return errors.New("cannot delete the only admin user")
		}
	}
	_, err := d.SQL.Exec(`DELETE FROM users WHERE id = ?`, id)
	return err
}

func (d *LibraryDB) CreateSession(tokenHash string, userID int64, expiresAt int64) error {
	now := time.Now().Unix()
	_, _ = d.SQL.Exec(`DELETE FROM sessions WHERE expires_at < ?`, now)
	_, err := d.SQL.Exec(`INSERT INTO sessions (token_hash, user_id, expires_at, created_at) VALUES (?, ?, ?, ?)`, tokenHash, userID, expiresAt, now)
	return err
}

func (d *LibraryDB) GetSessionUser(tokenHash string) (*User, error) {
	now := time.Now().Unix()
	var u User
	var active int
	err := d.SQL.QueryRow(`
		SELECT u.id, u.username, u.display_name, u.password_hash, u.role, u.active, u.created_at, u.last_login_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ?`,
		tokenHash, now,
	).Scan(&u.ID, &u.Username, &u.DisplayName, &u.PasswordHash, &u.Role, &active, &u.CreatedAt, &u.LastLoginAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.Active = active != 0
	if !u.Active {
		return nil, ErrNotFound
	}
	return &u, nil
}

func (d *LibraryDB) DeleteSession(tokenHash string) error {
	_, err := d.SQL.Exec(`DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
	return err
}

func (d *LibraryDB) DeleteUserSessions(userID int64) error {
	_, err := d.SQL.Exec(`DELETE FROM sessions WHERE user_id = ?`, userID)
	return err
}

// --- Library Roots & Folder Overrides ---

func (d *LibraryDB) AddLibraryRoot(path, label, scanMode string) (*LibraryRoot, error) {
	clean := filepath.Clean(strings.TrimSpace(path))
	if label = strings.TrimSpace(label); label == "" {
		label = filepath.Base(clean)
		if label == "" || label == "." || label == string(filepath.Separator) {
			label = clean
		}
	}
	if scanMode != "courses" && scanMode != "uncategorised" {
		scanMode = "courses"
	}
	now := time.Now().Unix()
	res, err := d.SQL.Exec(
		`INSERT INTO library_roots (path, label, scan_mode, enabled, created_at) VALUES (?, ?, ?, 1, ?)`,
		clean, label, scanMode, now,
	)
	if err != nil {
		if isUniqueErr(err) {
			return nil, ErrDuplicate
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &LibraryRoot{
		ID:        id,
		Path:      clean,
		Label:     label,
		ScanMode:  scanMode,
		Enabled:   true,
		CreatedAt: now,
	}, nil
}

func (d *LibraryDB) ListLibraryRoots() ([]LibraryRoot, error) {
	rows, err := d.SQL.Query(`
		SELECT r.id, r.path, r.label, r.scan_mode, r.enabled, r.last_scan_at, r.created_at,
		       (SELECT COUNT(*) FROM courses c WHERE c.root_id = r.id AND c.missing_flag = 0),
		       (SELECT COUNT(*) FROM videos v WHERE v.root_id = r.id AND v.missing_flag = 0)
		FROM library_roots r
		ORDER BY r.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LibraryRoot
	for rows.Next() {
		var r LibraryRoot
		var enabled int
		if err := rows.Scan(&r.ID, &r.Path, &r.Label, &r.ScanMode, &enabled, &r.LastScanAt, &r.CreatedAt, &r.CourseCnt, &r.VideoCnt); err != nil {
			return nil, err
		}
		r.Enabled = enabled != 0
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *LibraryDB) GetLibraryRoot(id int64) (*LibraryRoot, error) {
	var r LibraryRoot
	var enabled int
	err := d.SQL.QueryRow(`SELECT id, path, label, scan_mode, enabled, last_scan_at, created_at FROM library_roots WHERE id = ?`, id).
		Scan(&r.ID, &r.Path, &r.Label, &r.ScanMode, &enabled, &r.LastScanAt, &r.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r.Enabled = enabled != 0
	return &r, nil
}

func (d *LibraryDB) UpdateLibraryRoot(id int64, label, scanMode string) error {
	if scanMode != "courses" && scanMode != "uncategorised" {
		return fmt.Errorf("invalid scan_mode %q", scanMode)
	}
	res, err := d.SQL.Exec(`UPDATE library_roots SET label = COALESCE(NULLIF(?, ''), label), scan_mode = ? WHERE id = ?`, strings.TrimSpace(label), scanMode, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *LibraryDB) TouchLibraryRootScan(id int64) error {
	_, err := d.SQL.Exec(`UPDATE library_roots SET last_scan_at = ? WHERE id = ?`, time.Now().Unix(), id)
	return err
}

func (d *LibraryDB) DeleteLibraryRoot(id int64) error {
	_, err := d.SQL.Exec(`DELETE FROM library_roots WHERE id = ?`, id)
	return err
}

func (d *LibraryDB) GetFolderOverrides(rootID int64) (map[string]string, error) {
	rows, err := d.SQL.Query(`SELECT folder_rel_path, mode FROM folder_overrides WHERE root_id = ?`, rootID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := make(map[string]string)
	for rows.Next() {
		var p, mode string
		if err := rows.Scan(&p, &mode); err != nil {
			return nil, err
		}
		m[p] = mode
	}
	return m, rows.Err()
}

// SetFolderOverride persists a Course <-> Uncategorised toggle for an immediate subfolder of a root
// and immediately updates courses/videos/artifacts in library.db without requiring a full disk rescan.
func (d *LibraryDB) SetFolderOverride(rootID int64, folderRelPath, mode string) error {
	folderRelPath = strings.TrimSpace(folderRelPath)
	if folderRelPath == "" {
		return errors.New("folder_rel_path is required")
	}
	if mode != "course" && mode != "uncategorised" {
		return fmt.Errorf("invalid mode %q", mode)
	}
	root, err := d.GetLibraryRoot(rootID)
	if err != nil {
		return err
	}

	tx, err := d.SQL.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	_, err = tx.Exec(`
		INSERT INTO folder_overrides (root_id, folder_rel_path, mode)
		VALUES (?, ?, ?)
		ON CONFLICT(root_id, folder_rel_path) DO UPDATE SET mode = excluded.mode`,
		rootID, folderRelPath, mode,
	)
	if err != nil {
		return err
	}

	dirPath := filepath.Join(root.Path, filepath.FromSlash(folderRelPath))
	now := time.Now().Unix()

	if mode == "uncategorised" {
		// Detach videos and artifacts in this folder from any course, then remove the course row.
		if _, err := tx.Exec(`UPDATE videos SET course_id = NULL, updated_at = ? WHERE root_id = ? AND folder_rel_path = ?`, now, rootID, folderRelPath); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE artifacts SET course_id = NULL WHERE root_id = ? AND folder_rel_path = ?`, rootID, folderRelPath); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM courses WHERE root_id = ? AND rel_path = ?`, rootID, folderRelPath); err != nil {
			return err
		}
	} else {
		// Create or reactivate Course row and attach videos + artifacts from this folder.
		name := filepath.Base(filepath.FromSlash(folderRelPath))
		_, err := tx.Exec(`
			INSERT INTO courses (root_id, name, dir_path, rel_path, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)
			ON CONFLICT(dir_path) DO UPDATE SET missing_flag = 0, updated_at = excluded.updated_at`,
			rootID, name, dirPath, folderRelPath, now, now,
		)
		if err != nil {
			return err
		}
		var courseID int64
		if err := tx.QueryRow(`SELECT id FROM courses WHERE dir_path = ?`, dirPath).Scan(&courseID); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE videos SET course_id = ?, updated_at = ? WHERE root_id = ? AND folder_rel_path = ?`, courseID, now, rootID, folderRelPath); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE artifacts SET course_id = ? WHERE root_id = ? AND folder_rel_path = ?`, courseID, rootID, folderRelPath); err != nil {
			return err
		}
		if err := recomputeCourseStatsTx(tx, courseID); err != nil {
			return err
		}
	}

	return tx.Commit()
}

func recomputeCourseStatsTx(tx *sql.Tx, courseID int64) error {
	var videoCnt int
	var totalDur float64
	if err := tx.QueryRow(`SELECT COUNT(*), COALESCE(SUM(duration_sec), 0) FROM videos WHERE course_id = ? AND missing_flag = 0`, courseID).Scan(&videoCnt, &totalDur); err != nil {
		return err
	}
	var artCnt int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM artifacts WHERE course_id = ? AND missing_flag = 0`, courseID).Scan(&artCnt); err != nil {
		return err
	}
	var coverID int64
	_ = tx.QueryRow(`SELECT id FROM videos WHERE course_id = ? AND missing_flag = 0 ORDER BY section_sort_key ASC, title_sort_key ASC LIMIT 1`, courseID).Scan(&coverID)
	_, err := tx.Exec(`UPDATE courses SET video_count = ?, artifact_count = ?, total_duration_sec = ?, cover_video_id = CASE WHEN cover_video_id = 0 THEN ? ELSE cover_video_id END, updated_at = ? WHERE id = ?`,
		videoCnt, artCnt, totalDur, coverID, time.Now().Unix(), courseID)
	return err
}

func (d *LibraryDB) RecomputeAllCourseStats() error {
	tx, err := d.SQL.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT id FROM courses`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		if err := recomputeCourseStatsTx(tx, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *LibraryDB) ListFolders(rootID int64) ([]FolderEntry, error) {
	query := `
		SELECT v.root_id, r.label, r.scan_mode, v.folder_rel_path,
		       COUNT(v.id) AS vcnt,
		       (SELECT COUNT(*) FROM artifacts a WHERE a.root_id = v.root_id AND a.folder_rel_path = v.folder_rel_path AND a.missing_flag = 0) AS acnt,
		       MAX(v.course_id) AS cid
		FROM videos v
		JOIN library_roots r ON r.id = v.root_id
		WHERE v.missing_flag = 0 AND v.folder_rel_path != ''
	`
	var args []any
	if rootID > 0 {
		query += ` AND v.root_id = ?`
		args = append(args, rootID)
	}
	query += ` GROUP BY v.root_id, v.folder_rel_path ORDER BY r.id ASC, v.folder_rel_path COLLATE NOCASE ASC`

	rows, err := d.SQL.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []FolderEntry
	for rows.Next() {
		var f FolderEntry
		var cid sql.NullInt64
		if err := rows.Scan(&f.RootID, &f.RootLabel, &f.RootScanMode, &f.FolderRelPath, &f.VideoCount, &f.ArtifactCount, &cid); err != nil {
			return nil, err
		}
		if cid.Valid {
			v := cid.Int64
			f.CourseID = &v
			f.EffectiveMode = "course"
		} else {
			f.EffectiveMode = "uncategorised"
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// --- Flat Tags ---

func (d *LibraryDB) CreateTag(name string) (*Tag, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("tag name required")
	}
	slug := Slugify(name)
	now := time.Now().Unix()
	res, err := d.SQL.Exec(`INSERT INTO tags (name, slug, created_at) VALUES (?, ?, ?)`, name, slug, now)
	if err != nil {
		if isUniqueErr(err) {
			// Return existing tag if name already exists
			return d.GetTagByName(name)
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return &Tag{ID: id, Name: name, Slug: slug, CreatedAt: now}, nil
}

func (d *LibraryDB) GetTagByName(name string) (*Tag, error) {
	var t Tag
	err := d.SQL.QueryRow(`SELECT id, name, slug, created_at FROM tags WHERE name = ?`, strings.TrimSpace(name)).
		Scan(&t.ID, &t.Name, &t.Slug, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &t, err
}

func (d *LibraryDB) ListTags() ([]Tag, error) {
	rows, err := d.SQL.Query(`
		SELECT t.id, t.name, t.slug, t.created_at,
		       (SELECT COUNT(*) FROM course_tags ct JOIN courses c ON c.id = ct.course_id WHERE ct.tag_id = t.id AND c.missing_flag = 0) AS ccnt,
		       (SELECT COUNT(DISTINCT v.id) FROM videos v
		        LEFT JOIN video_tags vt ON vt.video_id = v.id AND vt.tag_id = t.id
		        LEFT JOIN course_tags ct ON ct.course_id = v.course_id AND ct.tag_id = t.id
		        WHERE v.missing_flag = 0 AND (vt.tag_id IS NOT NULL OR ct.tag_id IS NOT NULL)) AS vcnt
		FROM tags t
		ORDER BY t.name COLLATE NOCASE ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Tag
	for rows.Next() {
		var t Tag
		if err := rows.Scan(&t.ID, &t.Name, &t.Slug, &t.CreatedAt, &t.CourseCount, &t.VideoCount); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (d *LibraryDB) RenameTag(id int64, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("tag name required")
	}
	res, err := d.SQL.Exec(`UPDATE tags SET name = ?, slug = ? WHERE id = ?`, name, Slugify(name), id)
	if err != nil {
		if isUniqueErr(err) {
			return ErrDuplicate
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *LibraryDB) DeleteTag(id int64) error {
	_, err := d.SQL.Exec(`DELETE FROM tags WHERE id = ?`, id)
	return err
}

// MergeTags moves all course_tags and video_tags from sourceTagID to targetTagID
// (deduplicating overlaps via INSERT OR IGNORE) and deletes sourceTagID atomically.
func (d *LibraryDB) MergeTags(sourceTagID, targetTagID int64) (coursesMoved, videosMoved int64, err error) {
	if sourceTagID <= 0 || targetTagID <= 0 {
		return 0, 0, errors.New("valid source_tag_id and target_tag_id are required")
	}
	if sourceTagID == targetTagID {
		return 0, 0, errors.New("cannot merge a tag into itself")
	}

	tx, err := d.SQL.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	var exists int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM tags WHERE id IN (?, ?)`, sourceTagID, targetTagID).Scan(&exists); err != nil {
		return 0, 0, err
	}
	if exists != 2 {
		return 0, 0, ErrNotFound
	}

	rc, err := tx.Exec(`INSERT OR IGNORE INTO course_tags (course_id, tag_id) SELECT course_id, ? FROM course_tags WHERE tag_id = ?`, targetTagID, sourceTagID)
	if err != nil {
		return 0, 0, err
	}
	rv, err := tx.Exec(`INSERT OR IGNORE INTO video_tags (video_id, tag_id) SELECT video_id, ? FROM video_tags WHERE tag_id = ?`, targetTagID, sourceTagID)
	if err != nil {
		return 0, 0, err
	}
	if _, err := tx.Exec(`DELETE FROM tags WHERE id = ?`, sourceTagID); err != nil {
		return 0, 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	coursesMoved, _ = rc.RowsAffected()
	videosMoved, _ = rv.RowsAffected()
	return coursesMoved, videosMoved, nil
}

func (d *LibraryDB) SetCourseTags(courseID int64, tagIDs []int64) error {
	tx, err := d.SQL.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM course_tags WHERE course_id = ?`, courseID); err != nil {
		return err
	}
	for _, tid := range tagIDs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO course_tags (course_id, tag_id) VALUES (?, ?)`, courseID, tid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *LibraryDB) BulkModifyCourseTags(courseIDs, addTagIDs, removeTagIDs []int64) error {
	tx, err := d.SQL.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, cid := range courseIDs {
		for _, tid := range addTagIDs {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO course_tags (course_id, tag_id) VALUES (?, ?)`, cid, tid); err != nil {
				return err
			}
		}
		for _, tid := range removeTagIDs {
			if _, err := tx.Exec(`DELETE FROM course_tags WHERE course_id = ? AND tag_id = ?`, cid, tid); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (d *LibraryDB) SetVideoTags(videoID int64, tagIDs []int64) error {
	tx, err := d.SQL.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM video_tags WHERE video_id = ?`, videoID); err != nil {
		return err
	}
	for _, tid := range tagIDs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO video_tags (video_id, tag_id) VALUES (?, ?)`, videoID, tid); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *LibraryDB) BulkModifyVideoTags(videoIDs, addTagIDs, removeTagIDs []int64) error {
	tx, err := d.SQL.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, vid := range videoIDs {
		for _, tid := range addTagIDs {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO video_tags (video_id, tag_id) VALUES (?, ?)`, vid, tid); err != nil {
				return err
			}
		}
		for _, tid := range removeTagIDs {
			if _, err := tx.Exec(`DELETE FROM video_tags WHERE video_id = ? AND tag_id = ?`, vid, tid); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (d *LibraryDB) getCourseTagsMap(courseIDs []int64) (map[int64][]Tag, error) {
	out := make(map[int64][]Tag)
	if len(courseIDs) == 0 {
		return out, nil
	}
	ph := placeholders(len(courseIDs))
	args := make([]any, len(courseIDs))
	for i, id := range courseIDs {
		args[i] = id
	}
	rows, err := d.SQL.Query(`
		SELECT ct.course_id, t.id, t.name, t.slug
		FROM course_tags ct
		JOIN tags t ON t.id = ct.tag_id
		WHERE ct.course_id IN (`+ph+`)
		ORDER BY t.name COLLATE NOCASE ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int64
		var t Tag
		if err := rows.Scan(&cid, &t.ID, &t.Name, &t.Slug); err != nil {
			return nil, err
		}
		out[cid] = append(out[cid], t)
	}
	return out, rows.Err()
}

func (d *LibraryDB) getVideoTagsMap(videoIDs []int64) (map[int64][]Tag, error) {
	out := make(map[int64][]Tag)
	if len(videoIDs) == 0 {
		return out, nil
	}
	ph := placeholders(len(videoIDs))
	args := make([]any, len(videoIDs))
	for i, id := range videoIDs {
		args[i] = id
	}
	rows, err := d.SQL.Query(`
		SELECT vt.video_id, t.id, t.name, t.slug
		FROM video_tags vt
		JOIN tags t ON t.id = vt.tag_id
		WHERE vt.video_id IN (`+ph+`)
		ORDER BY t.name COLLATE NOCASE ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var vid int64
		var t Tag
		if err := rows.Scan(&vid, &t.ID, &t.Name, &t.Slug); err != nil {
			return nil, err
		}
		out[vid] = append(out[vid], t)
	}
	return out, rows.Err()
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// --- Courses & Videos Queries ---

type CourseFilter struct {
	UserID       int64
	RootID       int64
	Query        string
	TagIDs       []int64
	UntaggedOnly bool
	Sort         string // "name", "recent", "videos", "duration"
}

func (d *LibraryDB) ListCourses(f CourseFilter) ([]Course, error) {
	var conds []string
	var args []any

	conds = append(conds, "c.missing_flag = 0")
	if f.RootID > 0 {
		conds = append(conds, "c.root_id = ?")
		args = append(args, f.RootID)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + q + "%"
		conds = append(conds, `(c.name LIKE ? OR c.description LIKE ? OR EXISTS (SELECT 1 FROM course_tags ct JOIN tags t ON t.id = ct.tag_id WHERE ct.course_id = c.id AND t.name LIKE ?))`)
		args = append(args, like, like, like)
	}
	if f.UntaggedOnly {
		conds = append(conds, `NOT EXISTS (SELECT 1 FROM course_tags ct WHERE ct.course_id = c.id)`)
	} else {
		for _, tid := range f.TagIDs {
			conds = append(conds, `EXISTS (SELECT 1 FROM course_tags ct WHERE ct.course_id = c.id AND ct.tag_id = ?)`)
			args = append(args, tid)
		}
	}

	orderBy := "c.name COLLATE NOCASE ASC"
	switch f.Sort {
	case "recent":
		orderBy = "c.created_at DESC, c.name COLLATE NOCASE ASC"
	case "videos":
		orderBy = "c.video_count DESC, c.name COLLATE NOCASE ASC"
	case "duration":
		orderBy = "c.total_duration_sec DESC, c.name COLLATE NOCASE ASC"
	}

	sqlStr := `
		SELECT c.id, c.root_id, r.label, c.name, c.dir_path, c.rel_path, c.description,
		       c.cover_video_id, c.video_count, c.artifact_count, c.total_duration_sec, c.missing_flag,
		       c.created_at, c.updated_at,
		       (SELECT COUNT(*) FROM videos v JOIN watch_progress wp ON wp.video_id = v.id AND wp.user_id = ? AND wp.completed = 1 WHERE v.course_id = c.id AND v.missing_flag = 0) AS completed_cnt
		FROM courses c
		JOIN library_roots r ON r.id = c.root_id
		WHERE ` + strings.Join(conds, " AND ") + `
		ORDER BY ` + orderBy

	fullArgs := append([]any{f.UserID}, args...)
	rows, err := d.SQL.Query(sqlStr, fullArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var courses []Course
	var ids []int64
	for rows.Next() {
		var c Course
		var miss int
		if err := rows.Scan(&c.ID, &c.RootID, &c.RootLabel, &c.Name, &c.DirPath, &c.RelPath, &c.Description,
			&c.CoverVideoID, &c.VideoCount, &c.ArtifactCount, &c.TotalDurationSec, &miss, &c.CreatedAt, &c.UpdatedAt, &c.CompletedCount); err != nil {
			return nil, err
		}
		c.MissingFlag = miss != 0
		c.Tags = []Tag{}
		courses = append(courses, c)
		ids = append(ids, c.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	tagMap, err := d.getCourseTagsMap(ids)
	if err != nil {
		return nil, err
	}
	for i := range courses {
		if ts, ok := tagMap[courses[i].ID]; ok {
			courses[i].Tags = ts
		}
	}
	return courses, nil
}

func (d *LibraryDB) GetCourse(id, userID int64) (*Course, error) {
	var c Course
	var miss int
	err := d.SQL.QueryRow(`
		SELECT c.id, c.root_id, r.label, c.name, c.dir_path, c.rel_path, c.description,
		       c.cover_video_id, c.video_count, c.artifact_count, c.total_duration_sec, c.missing_flag,
		       c.created_at, c.updated_at,
		       (SELECT COUNT(*) FROM videos v JOIN watch_progress wp ON wp.video_id = v.id AND wp.user_id = ? AND wp.completed = 1 WHERE v.course_id = c.id AND v.missing_flag = 0) AS completed_cnt
		FROM courses c
		JOIN library_roots r ON r.id = c.root_id
		WHERE c.id = ?`, userID, id,
	).Scan(&c.ID, &c.RootID, &c.RootLabel, &c.Name, &c.DirPath, &c.RelPath, &c.Description,
		&c.CoverVideoID, &c.VideoCount, &c.ArtifactCount, &c.TotalDurationSec, &miss, &c.CreatedAt, &c.UpdatedAt, &c.CompletedCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c.MissingFlag = miss != 0
	tagMap, err := d.getCourseTagsMap([]int64{c.ID})
	if err != nil {
		return nil, err
	}
	c.Tags = tagMap[c.ID]
	if c.Tags == nil {
		c.Tags = []Tag{}
	}
	return &c, nil
}

type VideoFilter struct {
	UserID       int64
	RootID       int64
	CourseID     *int64 // non-nil filters to specific course
	OnlyUncat    bool   // course_id IS NULL
	Query        string
	TagIDs       []int64 // matches video direct tag OR parent course tag
	UntaggedOnly bool    // matches videos with neither direct tags nor course-inherited tags
	HasSubtitles bool
	Watched      string // "", "watched", "unwatched", "in_progress"
	Sort         string // "course", "name", "recent", "duration", "size"
	Limit        int
	Offset       int
}

func (d *LibraryDB) ListVideos(f VideoFilter) ([]Video, int, error) {
	var conds []string
	var args []any

	conds = append(conds, "v.missing_flag = 0")
	if f.RootID > 0 {
		conds = append(conds, "v.root_id = ?")
		args = append(args, f.RootID)
	}
	if f.OnlyUncat {
		conds = append(conds, "v.course_id IS NULL")
	} else if f.CourseID != nil {
		conds = append(conds, "v.course_id = ?")
		args = append(args, *f.CourseID)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + q + "%"
		conds = append(conds, `(v.title LIKE ? OR v.filename LIKE ? OR v.section_name LIKE ? OR COALESCE(c.name, '') LIKE ? OR EXISTS (SELECT 1 FROM video_tags vt JOIN tags t ON t.id = vt.tag_id WHERE vt.video_id = v.id AND t.name LIKE ?) OR EXISTS (SELECT 1 FROM course_tags ct JOIN tags t ON t.id = ct.tag_id WHERE ct.course_id = v.course_id AND t.name LIKE ?))`)
		args = append(args, like, like, like, like, like, like)
	}
	if f.UntaggedOnly {
		conds = append(conds, `NOT EXISTS (SELECT 1 FROM video_tags vt WHERE vt.video_id = v.id) AND (v.course_id IS NULL OR NOT EXISTS (SELECT 1 FROM course_tags ct WHERE ct.course_id = v.course_id))`)
	} else {
		for _, tid := range f.TagIDs {
			conds = append(conds, `(EXISTS (SELECT 1 FROM video_tags vt WHERE vt.video_id = v.id AND vt.tag_id = ?) OR (v.course_id IS NOT NULL AND EXISTS (SELECT 1 FROM course_tags ct WHERE ct.course_id = v.course_id AND ct.tag_id = ?)))`)
			args = append(args, tid, tid)
		}
	}
	if f.HasSubtitles {
		conds = append(conds, `EXISTS (SELECT 1 FROM subtitles s WHERE s.video_id = v.id)`)
	}
	switch f.Watched {
	case "watched":
		conds = append(conds, `COALESCE(wp.completed, 0) = 1`)
	case "unwatched":
		conds = append(conds, `COALESCE(wp.completed, 0) = 0`)
	case "in_progress":
		conds = append(conds, `COALESCE(wp.completed, 0) = 0 AND COALESCE(wp.position_sec, 0) > 1`)
	}

	whereSQL := strings.Join(conds, " AND ")

	var total int
	countSQL := `
		SELECT COUNT(*)
		FROM videos v
		LEFT JOIN courses c ON c.id = v.course_id
		LEFT JOIN watch_progress wp ON wp.video_id = v.id AND wp.user_id = ?
		WHERE ` + whereSQL
	if err := d.SQL.QueryRow(countSQL, append([]any{f.UserID}, args...)...).Scan(&total); err != nil {
		return nil, 0, err
	}

	orderBy := "v.section_sort_key ASC, v.title_sort_key ASC, v.id ASC"
	switch f.Sort {
	case "name":
		orderBy = "v.title_sort_key ASC, v.id ASC"
	case "recent":
		orderBy = "v.added_at DESC, v.id DESC"
	case "duration":
		orderBy = "v.duration_sec DESC, v.title_sort_key ASC"
	case "size":
		orderBy = "v.size_bytes DESC, v.title_sort_key ASC"
	case "watched_recent":
		orderBy = "COALESCE(wp.updated_at, 0) DESC, v.id DESC"
	}

	limit := f.Limit
	if limit <= 0 || limit > 2000 {
		limit = 200
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	listSQL := `
		SELECT v.id, v.root_id, v.course_id, COALESCE(c.name, ''), v.folder_rel_path, v.section_name,
		       v.title, v.filename, v.file_path, v.rel_path, v.ext, v.size_bytes, v.mtime_unix,
		       v.duration_sec, v.width, v.height, v.video_codec, v.audio_codec, v.playback_mode,
		       v.audio_needs_aac, v.probed, v.thumb_ready, v.missing_flag, v.added_at,
		       (SELECT COUNT(*) FROM subtitles s WHERE s.video_id = v.id) AS sub_cnt,
		       COALESCE(wp.position_sec, 0), COALESCE(wp.completed, 0)
		FROM videos v
		LEFT JOIN courses c ON c.id = v.course_id
		LEFT JOIN watch_progress wp ON wp.video_id = v.id AND wp.user_id = ?
		WHERE ` + whereSQL + `
		ORDER BY ` + orderBy + `
		LIMIT ? OFFSET ?`

	fullArgs := append([]any{f.UserID}, args...)
	fullArgs = append(fullArgs, limit, offset)
	rows, err := d.SQL.Query(listSQL, fullArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var vids []Video
	var vidIDs []int64
	courseIDSet := make(map[int64]struct{})
	for rows.Next() {
		v, err := scanVideoRow(rows)
		if err != nil {
			return nil, 0, err
		}
		vids = append(vids, v)
		vidIDs = append(vidIDs, v.ID)
		if v.CourseID != nil {
			courseIDSet[*v.CourseID] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	vTagMap, err := d.getVideoTagsMap(vidIDs)
	if err != nil {
		return nil, 0, err
	}
	var cIDs []int64
	for cid := range courseIDSet {
		cIDs = append(cIDs, cid)
	}
	cTagMap, err := d.getCourseTagsMap(cIDs)
	if err != nil {
		return nil, 0, err
	}

	for i := range vids {
		vids[i].Tags = vTagMap[vids[i].ID]
		if vids[i].Tags == nil {
			vids[i].Tags = []Tag{}
		}
		if vids[i].CourseID != nil {
			vids[i].CourseTags = cTagMap[*vids[i].CourseID]
		}
		if vids[i].CourseTags == nil {
			vids[i].CourseTags = []Tag{}
		}
	}

	return vids, total, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanVideoRow(s rowScanner) (Video, error) {
	var v Video
	var cid sql.NullInt64
	var aac, probed, thumb, miss, comp int
	err := s.Scan(
		&v.ID, &v.RootID, &cid, &v.CourseName, &v.FolderRelPath, &v.SectionName,
		&v.Title, &v.Filename, &v.FilePath, &v.RelPath, &v.Ext, &v.SizeBytes, &v.MtimeUnix,
		&v.DurationSec, &v.Width, &v.Height, &v.VideoCodec, &v.AudioCodec, &v.PlaybackMode,
		&aac, &probed, &thumb, &miss, &v.AddedAt, &v.SubtitleCount, &v.ProgressSec, &comp,
	)
	if err != nil {
		return v, err
	}
	if cid.Valid {
		x := cid.Int64
		v.CourseID = &x
	}
	v.AudioNeedsAAC = aac != 0
	v.Probed = probed != 0
	v.ThumbReady = thumb != 0
	v.MissingFlag = miss != 0
	v.Completed = comp != 0
	return v, nil
}

func (d *LibraryDB) GetVideo(id, userID int64) (*Video, error) {
	row := d.SQL.QueryRow(`
		SELECT v.id, v.root_id, v.course_id, COALESCE(c.name, ''), v.folder_rel_path, v.section_name,
		       v.title, v.filename, v.file_path, v.rel_path, v.ext, v.size_bytes, v.mtime_unix,
		       v.duration_sec, v.width, v.height, v.video_codec, v.audio_codec, v.playback_mode,
		       v.audio_needs_aac, v.probed, v.thumb_ready, v.missing_flag, v.added_at,
		       (SELECT COUNT(*) FROM subtitles s WHERE s.video_id = v.id) AS sub_cnt,
		       COALESCE(wp.position_sec, 0), COALESCE(wp.completed, 0)
		FROM videos v
		LEFT JOIN courses c ON c.id = v.course_id
		LEFT JOIN watch_progress wp ON wp.video_id = v.id AND wp.user_id = ?
		WHERE v.id = ?`, userID, id)
	v, err := scanVideoRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	subs, err := d.ListSubtitles(v.ID)
	if err != nil {
		return nil, err
	}
	v.Subtitles = subs
	vTagMap, _ := d.getVideoTagsMap([]int64{v.ID})
	v.Tags = vTagMap[v.ID]
	if v.Tags == nil {
		v.Tags = []Tag{}
	}
	if v.CourseID != nil {
		cTagMap, _ := d.getCourseTagsMap([]int64{*v.CourseID})
		v.CourseTags = cTagMap[*v.CourseID]
	}
	if v.CourseTags == nil {
		v.CourseTags = []Tag{}
	}
	return &v, nil
}

func (d *LibraryDB) ListSubtitles(videoID int64) ([]Subtitle, error) {
	rows, err := d.SQL.Query(`SELECT id, video_id, file_path, format, lang_code, label, is_default FROM subtitles WHERE video_id = ? ORDER BY is_default DESC, label ASC`, videoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Subtitle
	for rows.Next() {
		var s Subtitle
		var def int
		if err := rows.Scan(&s.ID, &s.VideoID, &s.FilePath, &s.Format, &s.LangCode, &s.Label, &def); err != nil {
			return nil, err
		}
		s.IsDefault = def != 0
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *LibraryDB) GetSubtitle(id int64) (*Subtitle, error) {
	var s Subtitle
	var def int
	err := d.SQL.QueryRow(`SELECT id, video_id, file_path, format, lang_code, label, is_default FROM subtitles WHERE id = ?`, id).
		Scan(&s.ID, &s.VideoID, &s.FilePath, &s.Format, &s.LangCode, &s.Label, &def)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.IsDefault = def != 0
	return &s, nil
}

func (d *LibraryDB) ListArtifactsByCourse(courseID int64) ([]Artifact, error) {
	rows, err := d.SQL.Query(`
		SELECT id, root_id, course_id, folder_rel_path, section_name, filename, file_path, rel_path, ext, kind, size_bytes
		FROM artifacts
		WHERE course_id = ? AND missing_flag = 0
		ORDER BY section_sort_key ASC, title_sort_key ASC, id ASC`, courseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanArtifacts(rows)
}

func (d *LibraryDB) ListUncategorisedArtifacts(rootID int64, query string) ([]Artifact, error) {
	var conds []string
	var args []any
	conds = append(conds, "course_id IS NULL", "missing_flag = 0")
	if rootID > 0 {
		conds = append(conds, "root_id = ?")
		args = append(args, rootID)
	}
	if q := strings.TrimSpace(query); q != "" {
		like := "%" + q + "%"
		conds = append(conds, "(filename LIKE ? OR rel_path LIKE ?)")
		args = append(args, like, like)
	}
	rows, err := d.SQL.Query(`
		SELECT id, root_id, course_id, folder_rel_path, section_name, filename, file_path, rel_path, ext, kind, size_bytes
		FROM artifacts
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY section_sort_key ASC, title_sort_key ASC, id ASC
		LIMIT 500`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanArtifacts(rows)
}

func scanArtifacts(rows *sql.Rows) ([]Artifact, error) {
	var out []Artifact
	for rows.Next() {
		var a Artifact
		var cid sql.NullInt64
		if err := rows.Scan(&a.ID, &a.RootID, &cid, &a.FolderRelPath, &a.SectionName, &a.Filename, &a.FilePath, &a.RelPath, &a.Ext, &a.Kind, &a.SizeBytes); err != nil {
			return nil, err
		}
		if cid.Valid {
			v := cid.Int64
			a.CourseID = &v
		}
		a.CanInline = a.Kind == "pdf" || a.Kind == "audio"
		out = append(out, a)
	}
	return out, rows.Err()
}

func (d *LibraryDB) GetArtifact(id int64) (*Artifact, error) {
	var a Artifact
	var cid sql.NullInt64
	err := d.SQL.QueryRow(`
		SELECT id, root_id, course_id, folder_rel_path, section_name, filename, file_path, rel_path, ext, kind, size_bytes
		FROM artifacts WHERE id = ?`, id,
	).Scan(&a.ID, &a.RootID, &cid, &a.FolderRelPath, &a.SectionName, &a.Filename, &a.FilePath, &a.RelPath, &a.Ext, &a.Kind, &a.SizeBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if cid.Valid {
		v := cid.Int64
		a.CourseID = &v
	}
	a.CanInline = a.Kind == "pdf" || a.Kind == "audio"
	return &a, nil
}

// --- Watch Progress ---

func (d *LibraryDB) UpsertWatchProgress(userID, videoID int64, posSec, durSec float64, completed *bool) (bool, error) {
	if posSec < 0 {
		posSec = 0
	}
	comp := 0
	if completed != nil {
		if *completed {
			comp = 1
		}
	} else {
		// Preserve already-completed status or mark complete at >= 90%.
		var prev int
		_ = d.SQL.QueryRow(`SELECT completed FROM watch_progress WHERE user_id = ? AND video_id = ?`, userID, videoID).Scan(&prev)
		if prev == 1 || (durSec > 5 && posSec/durSec >= 0.90) {
			comp = 1
		}
	}
	now := time.Now().Unix()
	_, err := d.SQL.Exec(`
		INSERT INTO watch_progress (user_id, video_id, position_sec, duration_sec, completed, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, video_id) DO UPDATE SET
			position_sec = excluded.position_sec,
			duration_sec = CASE WHEN excluded.duration_sec > 0 THEN excluded.duration_sec ELSE watch_progress.duration_sec END,
			completed = excluded.completed,
			updated_at = excluded.updated_at`,
		userID, videoID, posSec, durSec, comp, now,
	)
	return comp == 1, err
}

func (d *LibraryDB) DeleteWatchProgress(userID, videoID int64) error {
	_, err := d.SQL.Exec(`DELETE FROM watch_progress WHERE user_id = ? AND video_id = ?`, userID, videoID)
	return err
}

// --- Playlists ---

func (d *LibraryDB) CreatePlaylist(ownerID int64, name, desc string, isPublic bool) (*Playlist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("playlist name required")
	}
	pub := 0
	if isPublic {
		pub = 1
	}
	now := time.Now().Unix()
	res, err := d.SQL.Exec(
		`INSERT INTO playlists (owner_user_id, name, description, is_public, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		ownerID, name, strings.TrimSpace(desc), pub, now, now,
	)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return d.GetPlaylist(id, ownerID)
}

func (d *LibraryDB) ListPlaylists(userID int64) ([]Playlist, error) {
	rows, err := d.SQL.Query(`
		SELECT p.id, p.owner_user_id, u.display_name, p.name, p.description, p.is_public, p.created_at, p.updated_at,
		       (SELECT COUNT(*) FROM playlist_items pi JOIN videos v ON v.id = pi.video_id WHERE pi.playlist_id = p.id AND v.missing_flag = 0) AS cnt,
		       (SELECT COALESCE(SUM(v.duration_sec), 0) FROM playlist_items pi JOIN videos v ON v.id = pi.video_id WHERE pi.playlist_id = p.id AND v.missing_flag = 0) AS dur,
		       COALESCE((SELECT pi.video_id FROM playlist_items pi JOIN videos v ON v.id = pi.video_id WHERE pi.playlist_id = p.id AND v.missing_flag = 0 ORDER BY pi.position ASC LIMIT 1), 0) AS cover_id
		FROM playlists p
		JOIN users u ON u.id = p.owner_user_id
		WHERE p.owner_user_id = ? OR p.is_public = 1
		ORDER BY CASE WHEN p.owner_user_id = ? THEN 0 ELSE 1 END, p.updated_at DESC`,
		userID, userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Playlist
	for rows.Next() {
		var p Playlist
		var pub int
		if err := rows.Scan(&p.ID, &p.OwnerUserID, &p.OwnerName, &p.Name, &p.Description, &pub, &p.CreatedAt, &p.UpdatedAt, &p.ItemCount, &p.TotalDuration, &p.CoverVideoID); err != nil {
			return nil, err
		}
		p.IsPublic = pub != 0
		p.CanEdit = p.OwnerUserID == userID
		out = append(out, p)
	}
	return out, rows.Err()
}

func (d *LibraryDB) GetPlaylist(id, userID int64) (*Playlist, error) {
	var p Playlist
	var pub int
	err := d.SQL.QueryRow(`
		SELECT p.id, p.owner_user_id, u.display_name, p.name, p.description, p.is_public, p.created_at, p.updated_at,
		       (SELECT COUNT(*) FROM playlist_items pi JOIN videos v ON v.id = pi.video_id WHERE pi.playlist_id = p.id AND v.missing_flag = 0) AS cnt,
		       (SELECT COALESCE(SUM(v.duration_sec), 0) FROM playlist_items pi JOIN videos v ON v.id = pi.video_id WHERE pi.playlist_id = p.id AND v.missing_flag = 0) AS dur,
		       COALESCE((SELECT pi.video_id FROM playlist_items pi JOIN videos v ON v.id = pi.video_id WHERE pi.playlist_id = p.id AND v.missing_flag = 0 ORDER BY pi.position ASC LIMIT 1), 0) AS cover_id
		FROM playlists p
		JOIN users u ON u.id = p.owner_user_id
		WHERE p.id = ?`, id,
	).Scan(&p.ID, &p.OwnerUserID, &p.OwnerName, &p.Name, &p.Description, &pub, &p.CreatedAt, &p.UpdatedAt, &p.ItemCount, &p.TotalDuration, &p.CoverVideoID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.IsPublic = pub != 0
	if p.OwnerUserID != userID && !p.IsPublic {
		return nil, ErrUnauthorized
	}
	p.CanEdit = p.OwnerUserID == userID
	return &p, nil
}

func (d *LibraryDB) UpdatePlaylist(id, userID int64, name, desc string, isPublic bool) error {
	p, err := d.GetPlaylist(id, userID)
	if err != nil {
		return err
	}
	if p.OwnerUserID != userID {
		return ErrUnauthorized
	}
	pub := 0
	if isPublic {
		pub = 1
	}
	_, err = d.SQL.Exec(`UPDATE playlists SET name = COALESCE(NULLIF(?, ''), name), description = ?, is_public = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(name), strings.TrimSpace(desc), pub, time.Now().Unix(), id)
	return err
}

func (d *LibraryDB) DeletePlaylist(id, userID int64) error {
	p, err := d.GetPlaylist(id, userID)
	if err != nil {
		return err
	}
	if p.OwnerUserID != userID {
		return ErrUnauthorized
	}
	_, err = d.SQL.Exec(`DELETE FROM playlists WHERE id = ?`, id)
	return err
}

func (d *LibraryDB) ListPlaylistItems(playlistID, userID int64) ([]PlaylistItem, error) {
	if _, err := d.GetPlaylist(playlistID, userID); err != nil {
		return nil, err
	}
	rows, err := d.SQL.Query(`
		SELECT pi.id, pi.position,
		       v.id, v.root_id, v.course_id, COALESCE(c.name, ''), v.folder_rel_path, v.section_name,
		       v.title, v.filename, v.file_path, v.rel_path, v.ext, v.size_bytes, v.mtime_unix,
		       v.duration_sec, v.width, v.height, v.video_codec, v.audio_codec, v.playback_mode,
		       v.audio_needs_aac, v.probed, v.thumb_ready, v.missing_flag, v.added_at,
		       (SELECT COUNT(*) FROM subtitles s WHERE s.video_id = v.id) AS sub_cnt,
		       COALESCE(wp.position_sec, 0), COALESCE(wp.completed, 0)
		FROM playlist_items pi
		JOIN videos v ON v.id = pi.video_id
		LEFT JOIN courses c ON c.id = v.course_id
		LEFT JOIN watch_progress wp ON wp.video_id = v.id AND wp.user_id = ?
		WHERE pi.playlist_id = ? AND v.missing_flag = 0
		ORDER BY pi.position ASC, pi.id ASC`, userID, playlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PlaylistItem
	for rows.Next() {
		var item PlaylistItem
		var v Video
		var cid sql.NullInt64
		var aac, probed, thumb, miss, comp int
		if err := rows.Scan(
			&item.ID, &item.Position,
			&v.ID, &v.RootID, &cid, &v.CourseName, &v.FolderRelPath, &v.SectionName,
			&v.Title, &v.Filename, &v.FilePath, &v.RelPath, &v.Ext, &v.SizeBytes, &v.MtimeUnix,
			&v.DurationSec, &v.Width, &v.Height, &v.VideoCodec, &v.AudioCodec, &v.PlaybackMode,
			&aac, &probed, &thumb, &miss, &v.AddedAt, &v.SubtitleCount, &v.ProgressSec, &comp,
		); err != nil {
			return nil, err
		}
		if cid.Valid {
			x := cid.Int64
			v.CourseID = &x
		}
		v.AudioNeedsAAC = aac != 0
		v.Probed = probed != 0
		v.ThumbReady = thumb != 0
		v.MissingFlag = miss != 0
		v.Completed = comp != 0
		item.Video = v
		out = append(out, item)
	}
	return out, rows.Err()
}

func (d *LibraryDB) AddPlaylistItem(playlistID, userID, videoID int64) error {
	p, err := d.GetPlaylist(playlistID, userID)
	if err != nil {
		return err
	}
	if p.OwnerUserID != userID {
		return ErrUnauthorized
	}
	var maxPos int
	_ = d.SQL.QueryRow(`SELECT COALESCE(MAX(position), 0) FROM playlist_items WHERE playlist_id = ?`, playlistID).Scan(&maxPos)
	now := time.Now().Unix()
	_, err = d.SQL.Exec(`INSERT OR IGNORE INTO playlist_items (playlist_id, video_id, position, added_at) VALUES (?, ?, ?, ?)`,
		playlistID, videoID, maxPos+1, now)
	if err != nil {
		return err
	}
	_, _ = d.SQL.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`, now, playlistID)
	return nil
}

func (d *LibraryDB) RemovePlaylistItem(playlistID, userID, videoID int64) error {
	p, err := d.GetPlaylist(playlistID, userID)
	if err != nil {
		return err
	}
	if p.OwnerUserID != userID {
		return ErrUnauthorized
	}
	_, err = d.SQL.Exec(`DELETE FROM playlist_items WHERE playlist_id = ? AND video_id = ?`, playlistID, videoID)
	if err == nil {
		_, _ = d.SQL.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`, time.Now().Unix(), playlistID)
	}
	return err
}

func (d *LibraryDB) ReorderPlaylistItems(playlistID, userID int64, videoIDs []int64) error {
	p, err := d.GetPlaylist(playlistID, userID)
	if err != nil {
		return err
	}
	if p.OwnerUserID != userID {
		return ErrUnauthorized
	}
	tx, err := d.SQL.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for idx, vid := range videoIDs {
		if _, err := tx.Exec(`UPDATE playlist_items SET position = ? WHERE playlist_id = ? AND video_id = ?`, idx+1, playlistID, vid); err != nil {
			return err
		}
	}
	_, _ = tx.Exec(`UPDATE playlists SET updated_at = ? WHERE id = ?`, time.Now().Unix(), playlistID)
	return tx.Commit()
}

// --- Maintenance / Stats ---

type LibraryStats struct {
	RootCount     int `json:"root_count"`
	CourseCount   int `json:"course_count"`
	VideoCount    int `json:"video_count"`
	UncatCount    int `json:"uncat_count"`
	ArtifactCount int `json:"artifact_count"`
	SubtitleCount int `json:"subtitle_count"`
	TagCount      int `json:"tag_count"`
	UserCount     int `json:"user_count"`
	MissingCount  int `json:"missing_count"`
	UnprobedCount int `json:"unprobed_count"`
	MissingThumbs int `json:"missing_thumbs"`
}

func (d *LibraryDB) GetStats() (LibraryStats, error) {
	var s LibraryStats
	_ = d.SQL.QueryRow(`SELECT COUNT(*) FROM library_roots`).Scan(&s.RootCount)
	_ = d.SQL.QueryRow(`SELECT COUNT(*) FROM courses WHERE missing_flag = 0`).Scan(&s.CourseCount)
	_ = d.SQL.QueryRow(`SELECT COUNT(*) FROM videos WHERE missing_flag = 0`).Scan(&s.VideoCount)
	_ = d.SQL.QueryRow(`SELECT COUNT(*) FROM videos WHERE missing_flag = 0 AND course_id IS NULL`).Scan(&s.UncatCount)
	_ = d.SQL.QueryRow(`SELECT COUNT(*) FROM artifacts WHERE missing_flag = 0`).Scan(&s.ArtifactCount)
	_ = d.SQL.QueryRow(`SELECT COUNT(*) FROM subtitles`).Scan(&s.SubtitleCount)
	_ = d.SQL.QueryRow(`SELECT COUNT(*) FROM tags`).Scan(&s.TagCount)
	_ = d.SQL.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&s.UserCount)
	_ = d.SQL.QueryRow(`SELECT (SELECT COUNT(*) FROM videos WHERE missing_flag = 1) + (SELECT COUNT(*) FROM artifacts WHERE missing_flag = 1)`).Scan(&s.MissingCount)
	_ = d.SQL.QueryRow(`SELECT COUNT(*) FROM videos WHERE missing_flag = 0 AND probed = 0`).Scan(&s.UnprobedCount)
	_ = d.SQL.QueryRow(`SELECT COUNT(*) FROM videos WHERE missing_flag = 0 AND thumb_ready = 0`).Scan(&s.MissingThumbs)
	return s, nil
}

func (d *LibraryDB) PruneMissing() (int64, error) {
	tx, err := d.SQL.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	r1, err := tx.Exec(`DELETE FROM videos WHERE missing_flag = 1`)
	if err != nil {
		return 0, err
	}
	r2, err := tx.Exec(`DELETE FROM artifacts WHERE missing_flag = 1`)
	if err != nil {
		return 0, err
	}
	r3, err := tx.Exec(`DELETE FROM courses WHERE missing_flag = 1 OR (video_count = 0 AND artifact_count = 0)`)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	n1, _ := r1.RowsAffected()
	n2, _ := r2.RowsAffected()
	n3, _ := r3.RowsAffected()
	return n1 + n2 + n3, nil
}

func (d *LibraryDB) MarkVideoThumbReady(videoID int64) error {
	_, err := d.SQL.Exec(`UPDATE videos SET thumb_ready = 1 WHERE id = ?`, videoID)
	return err
}

func (d *LibraryDB) ListAllVideoIDs() (map[int64]struct{}, error) {
	rows, err := d.SQL.Query(`SELECT id FROM videos`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make(map[int64]struct{})
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids[id] = struct{}{}
	}
	return ids, rows.Err()
}

// ScanOrphanThumbs inspects thumbsDir for <id>.jpg files without a matching videos row (ignoring *.tmp* files).
func (d *LibraryDB) ScanOrphanThumbs(thumbsDir string) (paths []string, totalBytes int64, err error) {
	if strings.TrimSpace(thumbsDir) == "" {
		return nil, 0, nil
	}
	entries, err := os.ReadDir(thumbsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, nil
		}
		return nil, 0, err
	}
	activeIDs, err := d.ListAllVideoIDs()
	if err != nil {
		return nil, 0, err
	}
	for _, de := range entries {
		if de.IsDir() {
			continue
		}
		name := de.Name()
		if !strings.HasSuffix(strings.ToLower(name), ".jpg") || strings.Contains(strings.ToLower(name), ".tmp") {
			continue
		}
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		vidID, perr := strconv.ParseInt(stem, 10, 64)
		if perr != nil || vidID <= 0 {
			continue
		}
		if _, ok := activeIDs[vidID]; !ok {
			full := filepath.Join(thumbsDir, name)
			if fi, serr := de.Info(); serr == nil {
				totalBytes += fi.Size()
			}
			paths = append(paths, full)
		}
	}
	return paths, totalBytes, nil
}

// CleanOrphanThumbs deletes orphaned <id>.jpg thumbnails on disk without touching *.tmp* files.
func (d *LibraryDB) CleanOrphanThumbs(thumbsDir string) (deleted int, reclaimedBytes int64, err error) {
	orphans, _, err := d.ScanOrphanThumbs(thumbsDir)
	if err != nil {
		return 0, 0, err
	}
	for _, p := range orphans {
		var sz int64
		if fi, serr := os.Stat(p); serr == nil {
			sz = fi.Size()
		}
		if rerr := os.Remove(p); rerr == nil {
			deleted++
			reclaimedBytes += sz
		}
	}
	return deleted, reclaimedBytes, nil
}

func fileSizeIfExists(path string) int64 {
	if fi, err := os.Stat(path); err == nil {
		return fi.Size()
	}
	return 0
}

// Compact runs WAL checkpoint + VACUUM + WAL checkpoint on library.db and reports combined DB+WAL size before & after.
func (d *LibraryDB) Compact() (beforeBytes, afterBytes int64, err error) {
	beforeBytes = fileSizeIfExists(d.Path) + fileSizeIfExists(d.Path+"-wal")
	if _, err := d.SQL.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		return beforeBytes, beforeBytes, fmt.Errorf("wal_checkpoint before vacuum: %w", err)
	}
	if _, err := d.SQL.Exec(`VACUUM`); err != nil {
		return beforeBytes, beforeBytes, fmt.Errorf("vacuum: %w", err)
	}
	_, _ = d.SQL.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	afterBytes = fileSizeIfExists(d.Path) + fileSizeIfExists(d.Path+"-wal")
	return beforeBytes, afterBytes, nil
}

type ZeroDurationVideo struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	CourseName string `json:"course_name"`
	FilePath   string `json:"file_path"`
	Ext        string `json:"ext"`
	SizeBytes  int64  `json:"size_bytes"`
}

type DocsOnlyCourse struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	RootLabel     string `json:"root_label"`
	ArtifactCount int    `json:"artifact_count"`
	DirPath       string `json:"dir_path"`
}

type HealthDiagnostics struct {
	LibraryDBBytes      int64               `json:"library_db_bytes"`
	LibraryWALBytes     int64               `json:"library_wal_bytes"`
	ChatDBBytes         int64               `json:"chat_db_bytes"`
	OrphanThumbCount    int                 `json:"orphan_thumb_count"`
	OrphanThumbBytes    int64               `json:"orphan_thumb_bytes"`
	UntaggedCourseCount int                 `json:"untagged_course_count"`
	UntaggedVideoCount  int                 `json:"untagged_video_count"`
	ZeroDurationVideos  []ZeroDurationVideo `json:"zero_duration_videos"`
	DocsOnlyCourses     []DocsOnlyCourse    `json:"docs_only_courses"`
}

func (d *LibraryDB) GetHealthDiagnostics(thumbsDir, chatDBPath string) (HealthDiagnostics, error) {
	h := HealthDiagnostics{
		LibraryDBBytes:     fileSizeIfExists(d.Path),
		LibraryWALBytes:    fileSizeIfExists(d.Path + "-wal"),
		ChatDBBytes:        fileSizeIfExists(chatDBPath) + fileSizeIfExists(chatDBPath+"-wal"),
		ZeroDurationVideos: []ZeroDurationVideo{},
		DocsOnlyCourses:    []DocsOnlyCourse{},
	}

	if orphans, obytes, err := d.ScanOrphanThumbs(thumbsDir); err == nil {
		h.OrphanThumbCount = len(orphans)
		h.OrphanThumbBytes = obytes
	}

	_ = d.SQL.QueryRow(`SELECT COUNT(*) FROM courses c WHERE c.missing_flag = 0 AND NOT EXISTS (SELECT 1 FROM course_tags ct WHERE ct.course_id = c.id)`).Scan(&h.UntaggedCourseCount)
	_ = d.SQL.QueryRow(`SELECT COUNT(*) FROM videos v WHERE v.missing_flag = 0 AND NOT EXISTS (SELECT 1 FROM video_tags vt WHERE vt.video_id = v.id) AND (v.course_id IS NULL OR NOT EXISTS (SELECT 1 FROM course_tags ct WHERE ct.course_id = v.course_id))`).Scan(&h.UntaggedVideoCount)

	zRows, err := d.SQL.Query(`
		SELECT v.id, v.title, COALESCE(c.name, ''), v.file_path, v.ext, v.size_bytes
		FROM videos v
		LEFT JOIN courses c ON c.id = v.course_id
		WHERE v.missing_flag = 0 AND v.probed = 1 AND v.duration_sec <= 0
		ORDER BY v.file_path ASC
		LIMIT 200`)
	if err == nil {
		defer zRows.Close()
		for zRows.Next() {
			var zv ZeroDurationVideo
			if err := zRows.Scan(&zv.ID, &zv.Title, &zv.CourseName, &zv.FilePath, &zv.Ext, &zv.SizeBytes); err == nil {
				h.ZeroDurationVideos = append(h.ZeroDurationVideos, zv)
			}
		}
	}

	dRows, err := d.SQL.Query(`
		SELECT c.id, c.name, r.label, c.artifact_count, c.dir_path
		FROM courses c
		JOIN library_roots r ON r.id = c.root_id
		WHERE c.missing_flag = 0 AND c.video_count = 0
		ORDER BY c.name COLLATE NOCASE ASC
		LIMIT 200`)
	if err == nil {
		defer dRows.Close()
		for dRows.Next() {
			var dc DocsOnlyCourse
			if err := dRows.Scan(&dc.ID, &dc.Name, &dc.RootLabel, &dc.ArtifactCount, &dc.DirPath); err == nil {
				h.DocsOnlyCourses = append(h.DocsOnlyCourses, dc)
			}
		}
	}

	return h, nil
}
