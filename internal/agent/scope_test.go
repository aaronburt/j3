package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

func TestSystemPromptIncludesScopeGuard(t *testing.T) {
	b := &Brain{Dir: t.TempDir()}
	if err := b.SetSoul("Custom soul"); err != nil {
		t.Fatal(err)
	}
	a, _ := setup(t, &scriptedLLM{})
	a.Brain = b
	got := a.system(context.Background(), store.Session{WorkingDir: "/workspace"})
	if !strings.Contains(got, scopeNotice) {
		t.Fatalf("scope guard missing from system prompt: %s", got)
	}
}

func TestAttachmentOnlyPromptIsScoped(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{{Text: "ok"}}}
	a, _ := setup(t, script)
	if err := a.Store.CreateSession(context.Background(), store.Session{
		ID: "att", Title: defaultSessionTitle, Provider: "p", Model: "m", WorkingDir: "/workspace",
	}); err != nil {
		t.Fatal(err)
	}
	err := a.RunWithAttachments(context.Background(), "att", "", []Attachment{{
		Name: "shot.png", Path: "/workspace/uploads/shot.png", ContentType: "image/png",
	}}, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	script.mu.Lock()
	calls := append([][]schemas.ChatMessage(nil), script.calls...)
	script.mu.Unlock()
	if len(calls) == 0 {
		t.Fatal("no llm call")
	}
	last := calls[len(calls)-1]
	user := last[len(last)-1]
	text := messageText(user)
	if !strings.Contains(text, attachmentOnlyPrompt) {
		t.Fatalf("attachment prompt not scoped: %q", text)
	}
	if strings.Contains(text, "Please review the uploaded files.") {
		t.Fatalf("old attachment prompt still present: %q", text)
	}
	sess, err := a.Store.GetSession(context.Background(), "att")
	if err != nil {
		t.Fatal(err)
	}
	if sess.Title != "shot.png" {
		t.Fatalf("title = %q, want attachment name", sess.Title)
	}
}
