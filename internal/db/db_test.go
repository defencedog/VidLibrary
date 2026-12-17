package db

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLibraryDBUsersAndMaxLimit(t *testing.T) {
	dir := t.TempDir()
	ldb, err := OpenLibraryDB(filepath.Join(dir, "library.db"))
	if err != nil {
		t.Fatalf("OpenLibraryDB: %v", err)
	}
	defer ldb.Close()

	// Create 1 admin + 4 viewers = 5 users max.
	if _, err := ldb.CreateUser("admin", "Admin", "hash", "admin"); err != nil {
		t.Fatalf("create admin: %v", err)
	}
	for i := 1; i <= 4; i++ {
		if _, err := ldb.CreateUser("user"+string(rune('0'+i)), "User", "hash", "viewer"); err != nil {
			t.Fatalf("create viewer %d: %v", i, err)
		}
	}
	// 6th user must fail with ErrMaxUsers.
	if _, err := ldb.CreateUser("user6", "Sixth", "hash", "viewer"); err != ErrMaxUsers {
		t.Fatalf("expected ErrMaxUsers, got %v", err)
	}
}

func TestChatDBFlushAndVacuum(t *testing.T) {
	dir := t.TempDir()
	cdb, err := OpenChatDB(filepath.Join(dir, "chat.db"))
	if err != nil {
		t.Fatalf("OpenChatDB: %v", err)
	}
	defer cdb.Close()

	oldTS := time.Now().Add(-45 * 24 * time.Hour).Unix()
	nowTS := time.Now().Unix()

	if _, err := cdb.PostMessage(ChatMessage{UserID: 1, Username: "admin", DisplayName: "Admin", UserRole: "admin", Body: "Old msg", CreatedAt: oldTS}); err != nil {
		t.Fatal(err)
	}
	if _, err := cdb.PostMessage(ChatMessage{UserID: 2, Username: "ali", DisplayName: "Ali", UserRole: "viewer", Body: "Recent 1", CreatedAt: nowTS - 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := cdb.PostMessage(ChatMessage{UserID: 1, Username: "admin", DisplayName: "Admin", UserRole: "admin", Body: "Recent 2", RefType: "course", RefID: 7, RefTitle: "Aspen HYSYS", CreatedAt: nowTS}); err != nil {
		t.Fatal(err)
	}

	deleted, err := cdb.FlushOlderThanDays(30)
	if err != nil || deleted != 1 {
		t.Fatalf("FlushOlderThanDays: deleted=%d err=%v", deleted, err)
	}
	msgs, err := cdb.ListMessages(50, 0)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d err=%v", len(msgs), err)
	}
	if msgs[1].RefType != "course" || msgs[1].RefID != 7 {
		t.Fatalf("expected course ref preserved, got %+v", msgs[1])
	}

	deleted, err = cdb.FlushKeepLatest(1)
	if err != nil || deleted != 1 {
		t.Fatalf("FlushKeepLatest: deleted=%d err=%v", deleted, err)
	}

	deleted, err = cdb.FlushAll()
	if err != nil || deleted != 1 {
		t.Fatalf("FlushAll: deleted=%d err=%v", deleted, err)
	}
}

func TestMergeTagsDeduplicatesAssignments(t *testing.T) {
	dir := t.TempDir()
	ldb, err := OpenLibraryDB(filepath.Join(dir, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ldb.Close()

	root, err := ldb.AddLibraryRoot(filepath.Join(dir, "root"), "Root", "courses")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	resC1, _ := ldb.SQL.Exec(`INSERT INTO courses (root_id, name, dir_path, rel_path, created_at, updated_at) VALUES (?, 'C1', '/r/c1', 'c1', ?, ?)`, root.ID, now, now)
	c1, _ := resC1.LastInsertId()
	resC2, _ := ldb.SQL.Exec(`INSERT INTO courses (root_id, name, dir_path, rel_path, created_at, updated_at) VALUES (?, 'C2', '/r/c2', 'c2', ?, ?)`, root.ID, now, now)
	c2, _ := resC2.LastInsertId()

	tSrc, _ := ldb.CreateTag("valves")
	tDst, _ := ldb.CreateTag("valve")

	// C1 has BOTH tags (overlap), C2 has only source tag.
	_ = ldb.SetCourseTags(c1, []int64{tSrc.ID, tDst.ID})
	_ = ldb.SetCourseTags(c2, []int64{tSrc.ID})

	movedC, _, err := ldb.MergeTags(tSrc.ID, tDst.ID)
	if err != nil {
		t.Fatalf("MergeTags: %v", err)
	}
	if movedC != 1 {
		t.Fatalf("expected 1 newly added course_tag (C2), got %d", movedC)
	}
	tags, _ := ldb.ListTags()
	if len(tags) != 1 || tags[0].ID != tDst.ID || tags[0].CourseCount != 2 {
		t.Fatalf("expected 1 merged tag with 2 courses, got %+v", tags)
	}
}

func TestCompactAndOrphanThumbCleanup(t *testing.T) {
	dir := t.TempDir()
	ldb, err := OpenLibraryDB(filepath.Join(dir, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ldb.Close()

	root, _ := ldb.AddLibraryRoot(filepath.Join(dir, "root"), "Root", "courses")
	now := time.Now().Unix()
	resV, _ := ldb.SQL.Exec(`INSERT INTO videos (root_id, title, title_sort_key, filename, file_path, rel_path, ext, added_at, updated_at) VALUES (?, 'V1', 'v1', 'v1.mp4', '/r/v1.mp4', 'v1.mp4', '.mp4', ?, ?)`, root.ID, now, now)
	vidID, _ := resV.LastInsertId()

	thumbsDir := filepath.Join(dir, "thumbs")
	_ = os.MkdirAll(thumbsDir, 0o755)
	_ = os.WriteFile(filepath.Join(thumbsDir, "9999.jpg"), []byte("orphan"), 0o644)
	_ = os.WriteFile(filepath.Join(thumbsDir, "9999.jpg.tmp.jpg"), []byte("active-temp"), 0o644)
	_ = os.WriteFile(filepath.Join(thumbsDir, filepath.Base(filepath.Join("", "1.jpg"))), []byte("valid"), 0o644)
	if vidID != 1 {
		t.Fatalf("expected vidID=1, got %d", vidID)
	}

	deleted, bytesReclaimed, err := ldb.CleanOrphanThumbs(thumbsDir)
	if err != nil || deleted != 1 || bytesReclaimed != 6 {
		t.Fatalf("CleanOrphanThumbs: deleted=%d bytes=%d err=%v", deleted, bytesReclaimed, err)
	}
	if _, err := os.Stat(filepath.Join(thumbsDir, "9999.jpg.tmp.jpg")); err != nil {
		t.Fatalf("expected .tmp thumbnail to be preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(thumbsDir, "1.jpg")); err != nil {
		t.Fatalf("expected active video thumbnail to be preserved: %v", err)
	}

	before, after, err := ldb.Compact()
	if err != nil || before <= 0 || after <= 0 {
		t.Fatalf("Compact failed: before=%d after=%d err=%v", before, after, err)
	}
}
