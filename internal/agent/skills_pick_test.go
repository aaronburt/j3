package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

func pickAgent(t *testing.T, skills int, replies ...string) (*Agent, *scriptedLLM) {
	t.Helper()
	b := &Brain{Dir: t.TempDir()}
	for i := range skills {
		if err := b.SaveSkill(fmt.Sprintf("skill-%d", i), fmt.Sprintf("Does thing %d.", i), "body"); err != nil {
			t.Fatal(err)
		}
	}
	s := &scriptedLLM{}
	for _, r := range replies {
		s.turns = append(s.turns, llm.Turn{Text: r})
	}
	return &Agent{Brain: b, LLM: s}, s
}

func TestPickSkills(t *testing.T) {
	sess := store.Session{ID: "s", Provider: "p", Model: "m", WorkingDir: "/workspace"}
	history := []schemas.ChatMessage{textMessage(schemas.ChatMessageRoleUser, "do thing 2")}
	prompt := func(a *Agent) string {
		return messageText(a.request(context.Background(), sess, history)[0])
	}

	a, s := pickAgent(t, pickSkillsAbove+1, "skill-2, made-up-skill, skill-3")
	for range 2 { // the second step of a turn asks nothing again
		got := prompt(a)
		if !strings.Contains(got, "- skill-2: Does thing 2.\n- skill-3: Does thing 3.") || strings.Contains(got, "Does thing 4") || strings.Contains(got, "skill-4") || strings.Contains(got, "made-up") {
			t.Fatalf("only the picked skills:\n%s", got)
		}
	}
	if len(s.calls) != 1 {
		t.Fatalf("asked %d times", len(s.calls))
	}

	a, _ = pickAgent(t, pickSkillsAbove+1, "NONE")
	if got := prompt(a); !strings.Contains(got, "None was picked") || strings.Contains(got, "Does thing") {
		t.Fatalf("no skill fits:\n%s", got)
	}

	// A useless reply, even twice, leaves the whole list.
	a, _ = pickAgent(t, pickSkillsAbove+1, "I cannot say", "still not")
	if got := prompt(a); !strings.Contains(got, "Does thing 4.") {
		t.Fatalf("fallback should list everything:\n%s", got)
	}

	a, s = pickAgent(t, pickSkillsAbove)
	if got := prompt(a); !strings.Contains(got, "Does thing 4.") || len(s.calls) != 0 {
		t.Fatalf("few skills need no call (%d calls):\n%s", len(s.calls), got)
	}
}
