package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/llm"
)

// longTurnLLM keeps calling a tool, with large replies, and answers summary requests.
type longTurnLLM struct {
	steps, done, summaries int
	requests               [][]schemas.ChatMessage
}

func (l *longTurnLLM) StreamTurn(_ context.Context, _, _ string, msgs []schemas.ChatMessage, tools []schemas.ChatTool, _ func(string)) (llm.Turn, error) {
	if tools == nil {
		l.summaries++
		return llm.Turn{Text: "SUMMARY"}, nil
	}
	l.requests = append(l.requests, msgs)
	if l.done == l.steps {
		return llm.Turn{Text: "finished"}, nil
	}
	l.done++
	turn := toolTurn(fmt.Sprintf("c%d", l.done), "shell_exec", `{"command":"true"}`)
	turn.Text = strings.Repeat("x", 4000)
	return turn, nil
}

func TestCompactionInsideALongTurnKeepsTheRequest(t *testing.T) {
	l := &longTurnLLM{steps: 40}
	a, _ := setup(t, l)
	a.ContextTokens = 20000
	if err := a.Run(context.Background(), "s", "research air conditioners", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if l.done != 40 || l.summaries == 0 {
		t.Fatalf("steps %d, summaries %d", l.done, l.summaries)
	}
	for n, msgs := range l.requests {
		// System prompt, then the request, however far the turn has got.
		if msgs[1].Role != schemas.ChatMessageRoleUser || !strings.Contains(messageText(msgs[1]), "research air conditioners") {
			t.Fatalf("request %d starts with %s", n, msgs[1].Role)
		}
		if size := estimateTokens(msgs[1:]); size > 20000 {
			t.Fatalf("request %d holds %d tokens", n, size)
		}
		for i, m := range msgs {
			if m.Role == schemas.ChatMessageRoleTool && (msgs[i-1].ChatAssistantMessage == nil || len(msgs[i-1].ChatAssistantMessage.ToolCalls) == 0) {
				t.Fatalf("request %d: tool result without its call", n)
			}
		}
	}
}
