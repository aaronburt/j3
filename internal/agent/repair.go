package agent

import "github.com/maximhq/bifrost/core/schemas"

// interruptedResult stands in for the result of a call that has none, as when
// core was killed while it ran.
const interruptedResult = "Interrupted: no result was recorded, so this call may or may not have run. Check before running it again."

// answerToolCalls makes a stored history acceptable to a model provider, which
// refuses one holding a tool call without its result, or a result without its
// call. Each call is followed by its result, or by interruptedResult; other
// results are left out. Only the copy sent to the model changes.
func answerToolCalls(l loaded) loaded {
	var out loaded
	add := func(id int64, m schemas.ChatMessage) {
		out.ids = append(out.ids, id)
		out.msgs = append(out.msgs, m)
	}
	for i := 0; i < len(l.msgs); i++ {
		m := l.msgs[i]
		if m.Role == schemas.ChatMessageRoleTool {
			continue
		}
		add(l.ids[i], m)
		if m.ChatAssistantMessage == nil || len(m.ToolCalls) == 0 {
			continue
		}
		// Ids can repeat in later turns, so a result is only looked for before
		// the next assistant message.
		results := map[string]int{}
		for j := i + 1; j < len(l.msgs) && l.msgs[j].Role != schemas.ChatMessageRoleAssistant; j++ {
			if t := l.msgs[j].ChatToolMessage; l.msgs[j].Role == schemas.ChatMessageRoleTool && t != nil && t.ToolCallID != nil {
				results[*t.ToolCallID] = j
			}
		}
		for _, call := range m.ToolCalls {
			var id string
			if call.ID != nil {
				id = *call.ID
			}
			if j, ok := results[id]; ok {
				add(l.ids[j], l.msgs[j])
				continue
			}
			// It takes the call's message id: compaction never cuts before a result.
			result := textMessage(schemas.ChatMessageRoleTool, interruptedResult)
			result.ChatToolMessage = &schemas.ChatToolMessage{ToolCallID: &id}
			add(l.ids[i], result)
		}
	}
	return out
}
