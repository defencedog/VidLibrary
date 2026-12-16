package db

import (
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
