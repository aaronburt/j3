package agent

import (
	"strings"
	"testing"
	"time"

	"github.com/maximhq/bifrost/core/schemas"
)

func TestStampMessage(t *testing.T) {
	at := time.Date(2026, 12, 20, 0, 47, 18, 0, time.UTC)

	user := textMessage(schemas.ChatMessageRoleUser, "hello")
	stampMessage(&user, at)
	if got, want := messageText(user), "[2026-12-20T00:47:18Z] hello"; got != want {
		t.Fatalf("user = %q, want %q", got, want)
	}

	bot := textMessage(schemas.ChatMessageRoleAssistant, "hi")
	stampMessage(&bot, at.In(time.FixedZone("x", 3600)))
	if got, want := messageText(bot), "[2026-12-20T00:47:18Z] hi"; got != want {
		t.Fatalf("assistant = %q, want %q", got, want)
	}

	empty := textMessage(schemas.ChatMessageRoleAssistant, "")
	stampMessage(&empty, at)
	if messageText(empty) != "" {
		t.Fatalf("empty assistant text was stamped: %q", messageText(empty))
	}

	tool := textMessage(schemas.ChatMessageRoleTool, "out")
	stampMessage(&tool, at)
	if messageText(tool) != "out" {
		t.Fatalf("tool message was stamped: %q", messageText(tool))
	}

	orig := "keep"
	shared := schemas.ChatMessage{Role: schemas.ChatMessageRoleUser, Content: &schemas.ChatMessageContent{ContentStr: &orig}}
	stampMessage(&shared, at)
	if orig != "keep" {
		t.Fatalf("original string mutated: %q", orig)
	}
}

// unstamped returns a message's text without the leading [timestamp] that load adds.
func unstamped(m schemas.ChatMessage) string {
	text := messageText(m)
	if strings.HasPrefix(text, "[") {
		if _, rest, ok := strings.Cut(text, "] "); ok {
			return rest
		}
	}
	return text
}
