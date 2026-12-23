package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func open(t *testing.T) (*Store, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "jammy.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, path
}

func TestPragmasAndMigrationIdempotent(t *testing.T) {
	s, path := open(t)
	var mode string
	s.db.QueryRow("PRAGMA journal_mode").Scan(&mode)
	if mode != "wal" {
		t.Errorf("journal_mode %q", mode)
	}
	var fk int
	s.db.QueryRow("PRAGMA foreign_keys").Scan(&fk)
	if fk != 1 {
		t.Error("foreign_keys off")
	}
	s.Close()
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s2.Close()
}

func TestSessionsMessagesAndFTS(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	if err := s.CreateSession(ctx, Session{ID: "a", Title: "A", Provider: "p", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	s.CreateSession(ctx, Session{ID: "b", Title: "B", Provider: "p", Model: "m"})
	id1, err := s.AddMessage(ctx, Message{SessionID: "a", Role: "user", Text: "the zebracorn migration plan", TokensIn: 10, TokensOut: 5, CostUSD: 0.01})
	if err != nil {
		t.Fatal(err)
	}
	s.AddMessage(ctx, Message{SessionID: "b", Role: "assistant", Text: "unrelated text", TokensIn: 1, CostUSD: 0.02, ToolCallID: "call1"})

	hits, err := s.SearchMessages(ctx, "zebracorn", 5)
	if err != nil || len(hits) != 1 || hits[0].SessionID != "a" || hits[0].MessageID != id1 {
		t.Fatalf("hits %+v %v", hits, err)
	}

	msgs, _ := s.Messages(ctx, "b", 0)
	if len(msgs) != 1 || msgs[0].ToolCallID != "call1" || msgs[0].PayloadJSON != "{}" {
		t.Fatalf("%+v", msgs)
	}
	if after, _ := s.Messages(ctx, "a", id1); len(after) != 0 {
		t.Error("afterID filter")
	}
	in, out, cost, _ := s.SessionCost(ctx, "a")
	if in != 10 || out != 5 || cost != 0.01 {
		t.Errorf("cost %d %d %v", in, out, cost)
	}
	costs, err := s.SessionCosts(ctx)
	if err != nil || costs["a"].TokensIn != 10 || costs["a"].TokensOut != 5 || costs["a"].CostUSD != 0.01 || costs["b"].TokensIn != 1 {
		t.Fatalf("costs %+v %v", costs, err)
	}

	if err := s.DeleteSession(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if hits, _ := s.SearchMessages(ctx, "zebracorn", 5); len(hits) != 0 {
		t.Error("fts not cleaned by cascade delete")
	}
	if m, _ := s.Messages(ctx, "a", 0); len(m) != 0 {
		t.Error("messages not cascaded")
	}
}

func TestSessionMetadata(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	s.CreateSession(ctx, Session{ID: "a", Title: "A", Provider: "p", Model: "m"})
	s.RenameSession(ctx, "a", "Renamed")
	s.SetCompaction(ctx, "a", "summary", 42)
	got, err := s.GetSession(ctx, "a")
	if err != nil || got.Title != "Renamed" || got.CompactionSummary != "summary" || got.CompactedBeforeID != 42 || got.WorkingDir != "/workspace" {
		t.Fatalf("%+v %v", got, err)
	}
	list, _ := s.ListSessions(ctx)
	if len(list) != 1 {
		t.Error("list")
	}
}

func TestUpdateSession(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	if err := s.CreateSession(ctx, Session{ID: "a", Title: "A", Provider: "p", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	title := "B"
	if err := s.UpdateSession(ctx, "a", &title, nil, nil); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSession(ctx, "a")
	if err != nil || got.Title != "B" || got.Provider != "p" || got.Model != "m" {
		t.Fatalf("%+v %v", got, err)
	}
	provider, model := "q", "n"
	if err := s.UpdateSession(ctx, "a", nil, &provider, &model); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetSession(ctx, "a")
	if err != nil || got.Title != "B" || got.Provider != "q" || got.Model != "n" {
		t.Fatalf("%+v %v", got, err)
	}
	other := "x"
	if err := s.UpdateSession(ctx, "missing", &other, nil, nil); err != ErrNotFound {
		t.Fatalf("update missing: %v", err)
	}
	if err := s.DeleteSession(ctx, "missing"); err != ErrNotFound {
		t.Fatalf("delete missing: %v", err)
	}
}

func TestEgress(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	if err := s.SeedAllowlist(ctx, []string{"b.test", "a.test"}); err != nil {
		t.Fatal(err)
	}
	s.RemoveDomain(ctx, "a.test")
	s.SeedAllowlist(ctx, []string{"a.test", "c.test"})
	s.AddDomain(ctx, "d.test", "user")
	domains, _ := s.AllowedDomains(ctx)
	if len(domains) != 2 || domains[0] != "b.test" || domains[1] != "d.test" {
		t.Fatalf("seed must run once only: %v", domains)
	}
	s.LogEgress(ctx, "workspace", "x.test", "CONNECT", false)
	s.LogEgress(ctx, "browser", "y.test", "GET", true)
	log, _ := s.RecentEgress(ctx, 10)
	if len(log) != 2 || log[0].Domain != "y.test" || !log[0].Allowed || log[0].Source != "browser" || log[1].Allowed || log[1].Source != "workspace" {
		t.Fatalf("%+v", log)
	}
}

func TestAuditSourceMigrationOnExistingDB(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "jammy.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE egress_audit (
    id INTEGER PRIMARY KEY AUTOINCREMENT, domain TEXT NOT NULL,
    method TEXT NOT NULL, allowed INTEGER NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE sessions (id TEXT PRIMARY KEY, title TEXT NOT NULL);
CREATE TABLE messages (id INTEGER PRIMARY KEY, session_id TEXT NOT NULL, role TEXT NOT NULL, content_text TEXT NOT NULL);
CREATE TABLE cron_jobs (id TEXT PRIMARY KEY, name TEXT NOT NULL);
INSERT INTO egress_audit (domain, method, allowed) VALUES ('old.test', 'GET', 1);
PRAGMA user_version = 1;`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 14 {
		t.Fatalf("user_version %d", version)
	}
	if err := s.LogEgress(ctx, "browser", "new.test", "GET", false); err != nil {
		t.Fatal(err)
	}
	log, err := s.RecentEgress(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 2 || log[0].Source != "browser" || log[0].Domain != "new.test" || log[1].Source != "workspace" || log[1].Domain != "old.test" {
		t.Fatalf("%+v", log)
	}
}

func TestSettings(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	if _, _, err := s.GetSetting(ctx, "k"); err != ErrNotFound {
		t.Fatalf("got %v", err)
	}
	s.SetSetting(ctx, "k", []byte("v1"), false)
	s.SetSetting(ctx, "k", []byte("v2"), true)
	v, enc, err := s.GetSetting(ctx, "k")
	if err != nil || string(v) != "v2" || !enc {
		t.Fatalf("%q %v %v", v, enc, err)
	}
}

func TestCrons(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	s.SaveCron(ctx, CronJob{ID: "1", Name: "daily", Schedule: "0 9 * * *", Prompt: "hi", Enabled: true})
	s.SaveCron(ctx, CronJob{ID: "1", Name: "daily2", Schedule: "0 9 * * *", Prompt: "hi", MaxSteps: 5, Enabled: false})
	s.RecordCronRun(ctx, "1", "ok", "sess")
	jobs, err := s.ListCrons(ctx)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("%v %v", jobs, err)
	}
	j := jobs[0]
	if j.Name != "daily2" || j.MaxSteps != 5 || j.Enabled || j.LastStatus != "ok" || j.LastSessionID != "sess" || j.LastRunAt == nil {
		t.Fatalf("%+v", j)
	}
	s.DeleteCron(ctx, "1")
	if jobs, _ := s.ListCrons(ctx); len(jobs) != 0 {
		t.Error("delete")
	}
}

func TestDeleteMessageCascadesToolResults(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	s.CreateSession(ctx, Session{ID: "a", Title: "A", Provider: "p", Model: "m"})
	s.CreateSession(ctx, Session{ID: "b", Title: "B", Provider: "p", Model: "m"})
	u, _ := s.AddMessage(ctx, Message{SessionID: "a", Role: "user", Text: "run it"})
	as, _ := s.AddMessage(ctx, Message{SessionID: "a", Role: "assistant", PayloadJSON: `{"tool_calls":[{"id":"c1"}]}`})
	s.AddMessage(ctx, Message{SessionID: "a", Role: "tool", Text: "out", ToolCallID: "c1"})
	s.AddMessage(ctx, Message{SessionID: "b", Role: "tool", Text: "other", ToolCallID: "c1"})
	if err := s.DeleteMessage(ctx, "b", as); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-session delete: %v", err)
	}
	if err := s.DeleteMessage(ctx, "a", as); err != nil {
		t.Fatal(err)
	}
	msgs, _ := s.Messages(ctx, "a", 0)
	if len(msgs) != 1 || msgs[0].ID != u {
		t.Fatalf("%+v", msgs)
	}
	if other, _ := s.Messages(ctx, "b", 0); len(other) != 1 {
		t.Fatal("other session touched")
	}
	if err := s.DeleteMessage(ctx, "a", u); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMessage(ctx, "a", u); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want not found, got %v", err)
	}
}

func TestSubagentSessionsFollowParent(t *testing.T) {
	ctx := context.Background()
	s, _ := open(t)
	s.CreateSession(ctx, Session{ID: "p", Title: "P", Provider: "p", Model: "m"})
	s.CreateSession(ctx, Session{ID: "c", Title: "[subagent] x", Provider: "p", Model: "m", ParentID: "p"})
	got, err := s.GetSession(ctx, "c")
	if err != nil || got.ParentID != "p" {
		t.Fatalf("parent id = %q, %v", got.ParentID, err)
	}
	if err := s.DeleteSession(ctx, "p"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSession(ctx, "c"); err == nil {
		t.Error("subagent session survived its parent")
	}
}

// Goal chats made before they were marked are found by the database update.
func TestMarkingGoalChats(t *testing.T) {
	ctx := context.Background()
	s, err := Open(filepath.Join(t.TempDir(), "jammy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id, title := range map[string]string{"live": "Renamed by me", "deleted": "Goal: Sleep", "own": "Goal: setting tips"} {
		if err := s.CreateSession(ctx, Session{ID: id, Title: title}); err != nil {
			t.Fatal(err)
		}
	}
	for id, text := range map[string]string{"deleted": `Check in on my saved goal "Sleep".`, "own": "How do I set goals?"} {
		if _, err := s.AddMessage(ctx, Message{SessionID: id, Role: "user", Text: text, PayloadJSON: "{}"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CreateGoal(ctx, Goal{ID: "g", Title: "T", Objective: "O", Schedule: "0 9 * * *", Status: GoalActive, SessionID: "live"}); err != nil {
		t.Fatal(err)
	}
	// The statement that marks them, run again over these rows.
	sqlText, err := migrationFS.ReadFile("migrations/014_suggestions.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, update, ok := strings.Cut(string(sqlText), "\nUPDATE sessions")
	if !ok {
		t.Fatal("no update in the migration")
	}
	update, _, _ = strings.Cut(update, ";")
	if _, err := s.db.Exec("UPDATE sessions" + update); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"live": true, "deleted": true, "own": false} {
		if sess, err := s.GetSession(ctx, id); err != nil || sess.Goal != want {
			t.Fatalf("%s: goal %v %v", id, sess.Goal, err)
		}
	}
}
