package agent

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/store"
)

const (
	// pickSkillsAbove is how many skills the prompt simply lists. Past it, a
	// short separate model call picks the ones that fit the request.
	pickSkillsAbove  = 30
	maxPickedSkills  = 3
	maxCachedPicks   = 256
	pickRequests     = 3
	skillPickTimeout = 20 * time.Second

	skillPickPrompt = "Pick the skills that fit the user's latest request. Earlier requests are only there to explain it. Reply with up to 3 names from the list, best first, separated by commas, or NONE.\n"
)

var skillWord = regexp.MustCompile(`[a-z0-9][a-z0-9-]*`)

// skillPick is the answer for one request.
type skillPick struct{ names []string }

type pickCache struct {
	mu sync.Mutex
	m  map[string]skillPick
}

// pickSkills asks a model which skills fit the request. It returns nothing when
// there are few skills or the call fails, and the prompt then lists them all.
// The names are only ever ones that exist, so the reply grants nothing.
func (a *Agent) pickSkills(ctx context.Context, sess store.Session, history []schemas.ChatMessage) []skillPick {
	if a.Brain == nil || a.LLM == nil || sess.Provider == "" || sess.Model == "" {
		return nil
	}
	skills, err := a.Brain.Skills()
	if err != nil || len(skills) <= pickSkillsAbove {
		return nil
	}
	requests := recentUserRequests(history)
	if len(requests) == 0 {
		return nil
	}
	requests = requests[max(0, len(requests)-pickRequests):]
	var ask strings.Builder
	for _, r := range requests[:len(requests)-1] {
		fmt.Fprintf(&ask, "Earlier request: %s\n", r)
	}
	fmt.Fprintf(&ask, "Latest request: %s", requests[len(requests)-1])
	list := skillPickPrompt + skillLines(skills)

	key := sess.ID + "\x00" + list + "\x00" + ask.String()
	a.picks.mu.Lock()
	pick, known := a.picks.m[key]
	a.picks.mu.Unlock()
	if known {
		return []skillPick{pick}
	}

	msgs := []schemas.ChatMessage{
		textMessage(schemas.ChatMessageRoleSystem, list),
		textMessage(schemas.ChatMessageRoleUser, ask.String()),
	}
	provider, model := a.classifierModel(sess)
	_, ok, err := a.classifierCall(ctx, "skills", provider, model, skillPickTimeout, msgs, func(reply string) bool {
		var parsed bool
		pick, parsed = parseSkillPick(reply, skills)
		return parsed
	})
	if err != nil || !ok {
		return nil
	}
	a.picks.mu.Lock()
	if a.picks.m == nil || len(a.picks.m) >= maxCachedPicks {
		a.picks.m = map[string]skillPick{}
	}
	a.picks.m[key] = pick
	a.picks.mu.Unlock()
	return []skillPick{pick}
}

// parseSkillPick reads names out of a reply. It reports false when the reply
// holds neither a skill's name nor NONE.
func parseSkillPick(reply string, skills []Skill) (skillPick, bool) {
	var pick skillPick
	words := skillWord.FindAllString(strings.ToLower(reply), -1)
	for _, w := range words {
		isSkill := slices.ContainsFunc(skills, func(s Skill) bool { return s.Name == w })
		if isSkill && !slices.Contains(pick.names, w) && len(pick.names) < maxPickedSkills {
			pick.names = append(pick.names, w)
		}
	}
	return pick, len(pick.names) > 0 || slices.Contains(words, "none")
}

func skillLines(skills []Skill) string {
	var b strings.Builder
	for _, s := range skills {
		fmt.Fprintf(&b, "\n- %s: %s", s.Name, s.Description)
	}
	return b.String()
}

// skillSection is the prompt's part about skills: every skill described, or
// with a pick, only those. Naming the rest as well made the model choose worse
// once there were hundreds.
func skillSection(skills []Skill, picked []skillPick) string {
	if len(picked) == 0 {
		return "## Skills\nBefore you use any other tool on a request, check this list. If a skill fits, even one that looks easy, call skill_load for it first, then follow it." + skillLines(skills)
	}
	var fit []Skill
	for _, name := range picked[0].names {
		if i := slices.IndexFunc(skills, func(s Skill) bool { return s.Name == name }); i >= 0 {
			fit = append(fit, skills[i])
		}
	}
	out := "## Skills\nSkills are instructions for particular tasks."
	if len(fit) == 0 {
		out += " None was picked for this request."
	} else {
		out += " These fit this request. Before you use any other tool or answer, call skill_load for the first one that applies, then follow it." + skillLines(fit)
	}
	return out
}
