package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDailyBackupKeepsSevenAndRestores(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(filepath.Join(dir, "jammy.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CreateSession(ctx, Session{ID: "kept", Provider: "p", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for day := range 9 {
		if err := db.DailyBackup(ctx, dir, start.AddDate(0, 0, day)); err != nil {
			t.Fatal(err)
		}
	}
	names, err := Backups(dir)
	if err != nil || len(names) != 7 || names[0] != "jammy-2026-01-09.db" || names[6] != "jammy-2026-01-03.db" {
		t.Fatalf("backups %v, %v", names, err)
	}
	if err := db.DeleteSession(ctx, "kept"); err != nil {
		t.Fatal(err)
	}
	// A second copy on the same day must not replace the first.
	if err := db.DailyBackup(ctx, dir, start.AddDate(0, 0, 8)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Restore(dir, "../jammy.db"); err == nil {
		t.Fatal("restored a file that is not a backup")
	}
	bad := filepath.Join(dir, "backups", "jammy-2026-02-01.db")
	if err := os.WriteFile(bad, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(dir, filepath.Base(bad)); err == nil {
		t.Fatal("restored a damaged backup")
	}
	if err := Restore(dir, names[0]); err != nil {
		t.Fatal(err)
	}
	db, err = Open(filepath.Join(dir, "jammy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.GetSession(ctx, "kept"); err != nil {
		t.Fatalf("deleted chat not restored: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "jammy.db.before-restore")); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteMessageLeavesLaterResultWithSameCallID(t *testing.T) {
	ctx := context.Background()
	db, err := Open(filepath.Join(t.TempDir(), "jammy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.CreateSession(ctx, Session{ID: "s", Provider: "p", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	add := func(m Message) int64 {
		m.SessionID = "s"
		id, err := db.AddMessage(ctx, m)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	call := Message{Role: "assistant", PayloadJSON: `{"tool_calls":[{"id":"call_0"}]}`}
	first := add(call)
	add(Message{Role: "tool", ToolCallID: "call_0", Text: "old"})
	second := add(call)
	result := add(Message{Role: "tool", ToolCallID: "call_0", Text: "new"})
	if err := db.DeleteMessage(ctx, "s", first); err != nil {
		t.Fatal(err)
	}
	msgs, err := db.Messages(ctx, "s", 0)
	if err != nil || len(msgs) != 2 || msgs[0].ID != second || msgs[1].ID != result {
		t.Fatalf("messages %+v, %v", msgs, err)
	}
}
