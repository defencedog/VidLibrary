package auth

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"vidlibrary/internal/db"
)

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("s3cr3tPass!")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !VerifyPassword("s3cr3tPass!", hash) {
		t.Fatal("expected valid password to verify")
	}
	if VerifyPassword("wrong", hash) {
		t.Fatal("expected wrong password to fail")
	}
}

func TestSessionAndRoleMiddleware(t *testing.T) {
	ldb, err := db.OpenLibraryDB(filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ldb.Close()

	mgr := NewManager(ldb)
	adminHash, _ := HashPassword("admin123")
	viewerHash, _ := HashPassword("viewer123")

	admin, err := ldb.CreateUser("admin", "Admin", adminHash, "admin")
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := ldb.CreateUser("viewer1", "Viewer One", viewerHash, "viewer")
	if err != nil {
		t.Fatal(err)
	}

	// Authenticate check
	if _, err := mgr.Authenticate("viewer1", "viewer123"); err != nil {
		t.Fatalf("viewer auth failed: %v", err)
	}
	if _, err := mgr.Authenticate("viewer1", "badpass"); err == nil {
		t.Fatal("expected badpass to fail")
	}

	// Unauthenticated request -> 401
	protected := mgr.RequireAuth(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	adminOnly := mgr.RequireAdmin(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })

	rec := httptest.NewRecorder()
	protected(rec, httptest.NewRequest(http.MethodGet, "/api/test", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}

	// Viewer session -> 200 on RequireAuth, 403 on RequireAdmin
	loginRec := httptest.NewRecorder()
	if err := mgr.CreateSession(loginRec, viewer.ID); err != nil {
		t.Fatal(err)
	}
	viewerCookie := loginRec.Result().Cookies()[0]

	req := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	req.AddCookie(viewerCookie)
	rec = httptest.NewRecorder()
	protected(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for viewer, got %d", rec.Code)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/admin", nil)
	req2.AddCookie(viewerCookie)
	rec = httptest.NewRecorder()
	adminOnly(rec, req2)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer on admin endpoint, got %d", rec.Code)
	}

	// Admin session -> 200 on RequireAdmin
	adminRec := httptest.NewRecorder()
	if err := mgr.CreateSession(adminRec, admin.ID); err != nil {
		t.Fatal(err)
	}
	adminCookie := adminRec.Result().Cookies()[0]
	req3 := httptest.NewRequest(http.MethodPost, "/api/admin", nil)
	req3.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	adminOnly(rec, req3)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for admin, got %d", rec.Code)
	}
}
