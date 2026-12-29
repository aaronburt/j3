package agent

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/store"
)

func TestLoadAnswersInterruptedToolCalls(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(filepath.Join(t.TempDir(), "jammy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.CreateSession(ctx, store.Session{ID: "s", Provider: "p", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []struct{ role, payload string }{
		{"user", `{"role":"user","content":"go"}`},
		{"assistant", `{"role":"assistant","tool_calls":[{"id":"a","type":"function","function":{"name":"x","arguments":"{}"}},{"id":"b","type":"function","function":{"name":"x","arguments":"{}"}}]}`},
		{"tool", `{"role":"tool","content":"done a","tool_call_id":"a"}`},
		{"user", `{"role":"user","content":"still there?"}`},
		{"tool", `{"role":"tool","content":"stray","tool_call_id":"gone"}`},
		{"assistant", `{"role":"assistant","tool_calls":[{"id":"a","type":"function","function":{"name":"x","arguments":"{}"}}]}`},
	} {
		if _, err := db.AddMessage(ctx, store.Message{SessionID: "s", Role: r.role, PayloadJSON: r.payload}); err != nil {
			t.Fatal(err)
		}
	}
	sess, err := db.GetSession(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	l, err := (&Agent{Store: db}).load(ctx, sess)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, m := range l.msgs {
		s := string(m.Role)
		if m.ChatToolMessage != nil {
			s += " " + *m.ToolCallID
			if messageText(m) == interruptedResult {
				s += " interrupted"
			}
		}
		got = append(got, s)
	}
	want := "user,assistant,tool a,tool b interrupted,user,assistant,tool a interrupted"
	if strings.Join(got, ",") != want || len(l.ids) != len(l.msgs) {
		t.Fatalf("history %v", got)
	}
}
