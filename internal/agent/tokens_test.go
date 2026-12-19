package agent

import (
	"context"
	"errors"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

type fakeTokenCounterLLM struct {
	count int
	err   error
	calls int
}

func (f *fakeTokenCounterLLM) StreamTurn(_ context.Context, _, _ string, _ []schemas.ChatMessage, _ []schemas.ChatTool, onDelta func(string)) (llm.Turn, error) {
	onDelta("ok")
	return llm.Turn{Text: "ok"}, nil
}

func (f *fakeTokenCounterLLM) CountTokens(_ context.Context, _, _ string, _ []schemas.ChatMessage) (int, error) {
	f.calls++
	return f.count, f.err
}

func TestCountTokensFallback(t *testing.T) {
	fl := &fakeTokenCounterLLM{count: 1234}
	a, _ := setup(t, fl)
	sess := store.Session{ID: "s1", Provider: "openai", Model: "gpt-4o"}
	msgs := []schemas.ChatMessage{textMessage(schemas.ChatMessageRoleUser, "hello world")}

	if got := a.countTokens(context.Background(), sess, msgs); got != 1234 {
		t.Fatalf("expected exact count 1234, got %d", got)
	}
	if fl.calls != 1 {
		t.Fatalf("expected 1 CountTokens call, got %d", fl.calls)
	}

	fl.err = errors.New("unsupported")
	want := estimateTokens(msgs)
	if got := a.countTokens(context.Background(), sess, msgs); got != want {
		t.Fatalf("expected fallback estimate %d, got %d", want, got)
	}
}
