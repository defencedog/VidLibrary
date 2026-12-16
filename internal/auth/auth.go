package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"vidlibrary/internal/db"
)

const (
	SessionCookieName = "vidlibrary_session"
	SessionTTL        = 30 * 24 * time.Hour
	pbkdf2Iterations  = 120000
	pbkdf2KeyLen      = 32
)

type ctxKey struct{}

// Manager handles password hashing, login sessions, and HTTP auth middleware.
type Manager struct {
	ldb *db.LibraryDB
}

func NewManager(ldb *db.LibraryDB) *Manager {
	return &Manager{ldb: ldb}
}

// HashPassword hashes a plaintext password with a random 16-byte salt using PBKDF2-HMAC-SHA256.
func HashPassword(password string) (string, error) {
	if len(password) < 4 {
		return "", errors.New("password must be at least 4 characters")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk := pbkdf2SHA256([]byte(password), salt, pbkdf2Iterations, pbkdf2KeyLen)
	return fmt.Sprintf("pbkdf2_sha256$%d$%s$%s", pbkdf2Iterations, hex.EncodeToString(salt), hex.EncodeToString(dk)), nil
}

// VerifyPassword checks a plaintext password against a stored PBKDF2-HMAC-SHA256 hash.
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2_sha256" {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 10000 || iter > 2000000 {
		return false
	}
	salt, err := hex.DecodeString(parts[2])
	if err != nil || len(salt) < 8 {
		return false
	}
	want, err := hex.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false
	}
	got := pbkdf2SHA256([]byte(password), salt, iter, len(want))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// pbkdf2SHA256 implements RFC 2898 PBKDF2 using Go stdlib HMAC-SHA256.
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	hashLen := sha256.Size
	numBlocks := (keyLen + hashLen - 1) / hashLen
	dk := make([]byte, 0, numBlocks*hashLen)
	var blockBuf [4]byte

	for block := 1; block <= numBlocks; block++ {
		mac := hmac.New(sha256.New, password)
		mac.Write(salt)
		binary.BigEndian.PutUint32(blockBuf[:], uint32(block))
		mac.Write(blockBuf[:])
		u := mac.Sum(nil)
		t := make([]byte, len(u))
		copy(t, u)

		for i := 1; i < iter; i++ {
			mac.Reset()
			mac.Write(u)
			u = mac.Sum(u[:0])
			for j := range t {
				t[j] ^= u[j]
			}
		}
		dk = append(dk, t...)
	}
	return dk[:keyLen]
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func generateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// CreateSession issues a new login session and sets the HttpOnly session cookie.
func (m *Manager) CreateSession(w http.ResponseWriter, userID int64) error {
	raw, err := generateToken()
	if err != nil {
		return err
	}
	exp := time.Now().Add(SessionTTL)
	if err := m.ldb.CreateSession(hashToken(raw), userID, exp.Unix()); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    raw,
		Path:     "/",
		Expires:  exp,
		MaxAge:   int(SessionTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

// ClearSession deletes the active session from DB and expires the cookie.
func (m *Manager) ClearSession(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(SessionCookieName); err == nil && c.Value != "" {
		_ = m.ldb.DeleteSession(hashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
}

// Authenticate validates credentials and returns the active user.
func (m *Manager) Authenticate(username, password string) (*db.User, error) {
	u, err := m.ldb.GetUserByUsername(username)
	if err != nil {
		return nil, errors.New("invalid username or password")
	}
	if !u.Active {
		return nil, errors.New("account is disabled")
	}
	if !VerifyPassword(password, u.PasswordHash) {
		return nil, errors.New("invalid username or password")
	}
	_ = m.ldb.UpdateUserLogin(u.ID)
	return u, nil
}

// CurrentUser resolves the logged-in user from the request session cookie.
func (m *Manager) CurrentUser(r *http.Request) *db.User {
	c, err := r.Cookie(SessionCookieName)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return nil
	}
	u, err := m.ldb.GetSessionUser(hashToken(c.Value))
	if err != nil {
		return nil
	}
	return u
}

// UserFromContext extracts the authenticated user placed by RequireAuth.
func UserFromContext(ctx context.Context) *db.User {
	u, _ := ctx.Value(ctxKey{}).(*db.User)
	return u
}

// RequireAuth blocks unauthenticated requests with 401 JSON.
func (m *Manager) RequireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := m.CurrentUser(r)
		if u == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"authentication required"}`))
			return
		}
		ctx := context.WithValue(r.Context(), ctxKey{}, u)
		next(w, r.WithContext(ctx))
	}
}

// RequireAdmin blocks non-admin requests with 403 JSON.
func (m *Manager) RequireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return m.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		u := UserFromContext(r.Context())
		if u == nil || u.Role != "admin" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"admin privileges required"}`))
			return
		}
		next(w, r)
	})
}
