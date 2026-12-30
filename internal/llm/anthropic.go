package llm

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
)

const anthropicProvider = string(schemas.Anthropic)

// StatusHeading starts the part of the system prompt that differs on every
// call, such as the clock. It must be the last part. Anthropic caches a prompt
// up to its first change, so for Claude that part is sent after the history.
const StatusHeading = "## Status"

const statusPreface = "[Added by Jammy, not written by the user]\n"

// claudeModel is a Claude model's family and version (Opus 4.8 is 48).
type claudeModel struct {
	family  string
	version int
}

var claudeModelName = regexp.MustCompile(`^claude-(opus|sonnet|haiku|fable|mythos)-(\d)(?:-(\d))?(?:-(?:\d{8}|latest))?$`)

func parseClaudeModel(id string) (claudeModel, bool) {
	m := claudeModelName.FindStringSubmatch(strings.ToLower(config.NormalizeModelID(anthropicProvider, id)))
	if m == nil {
		return claudeModel{}, false
	}
	major, _ := strconv.Atoi(m[2])
	minor, _ := strconv.Atoi("0" + m[3])
	return claudeModel{family: m[1], version: major*10 + minor}, true
}

// alwaysThinks reports whether the model rejects thinking being turned off.
func (m claudeModel) alwaysThinks() bool {
	switch m.family {
	case "fable", "mythos":
		return true
	case "opus", "sonnet":
		return m.version >= 55
	}
	return false
}

// budgetThinking reports whether the model thinks to a fixed token budget.
// Such a model rejects a tool result unless the thinking that came before the
// tool call is sent back with it, and Jammy does not keep thinking.
func (m claudeModel) budgetThinking() bool { return m.version < 46 }

// claudeCapabilities tells Bifrost about models it does not know by name. It
// would otherwise cut their replies off at 4,096 tokens, thinking included, and
// send an "off" that they reject.
func claudeCapabilities(provider schemas.ModelProvider, model string) *schemas.ModelCapabilities {
	if provider != schemas.Anthropic {
		return nil
	}
	m, ok := parseClaudeModel(model)
	if !ok || m.version < 46 {
		return nil
	}
	return &schemas.ModelCapabilities{
		MaxOutputTokens:          new(128000),
		SupportsReasoningDisable: new(!m.alwaysThinks()),
	}
}

// claudeReasoning is the effort to send for the one that was asked for.
func claudeReasoning(model, effort string, tools bool) string {
	m, ok := parseClaudeModel(model)
	switch {
	case !ok || effort == "":
		return effort
	case effort == "none" && m.alwaysThinks():
		return "low"
	case effort != "none" && tools && m.budgetThinking():
		return ""
	}
	return effort
}

// claudePrompt marks what Anthropic should cache: the tools and system prompt,
// and the conversation so far. It copies what it changes.
func claudePrompt(msgs []schemas.ChatMessage) []schemas.ChatMessage {
	if len(msgs) < 2 || msgs[0].Role != schemas.ChatMessageRoleSystem || msgs[0].Content == nil || msgs[0].Content.ContentStr == nil {
		return msgs
	}
	system, status := *msgs[0].Content.ContentStr, ""
	if i := strings.LastIndex(system, "\n\n"+StatusHeading+"\n"); i > 0 {
		system, status = system[:i], strings.TrimSpace(system[i:])
	}
	out := slices.Clone(msgs)
	out[0].Content = &schemas.ChatMessageContent{ContentStr: &system}
	// A tool result must read the same on every call, marked or not.
	for i, m := range out {
		if m.Role == schemas.ChatMessageRoleTool {
			out[i].Content = asBlocks(m.Content)
		}
	}
	out[0] = cacheUpTo(out[0])
	out[len(out)-1] = cacheUpTo(out[len(out)-1])
	if status != "" {
		status = statusPreface + status
		out = append(out, schemas.ChatMessage{Role: schemas.ChatMessageRoleUser, Content: &schemas.ChatMessageContent{ContentStr: &status}})
	}
	return out
}

func asBlocks(c *schemas.ChatMessageContent) *schemas.ChatMessageContent {
	if c == nil || c.ContentStr == nil || *c.ContentStr == "" {
		return c
	}
	return &schemas.ChatMessageContent{ContentBlocks: []schemas.ChatContentBlock{{Type: schemas.ChatContentBlockTypeText, Text: c.ContentStr}}}
}

func cacheUpTo(msg schemas.ChatMessage) schemas.ChatMessage {
	content := asBlocks(msg.Content)
	if content == nil || len(content.ContentBlocks) == 0 {
		return msg
	}
	blocks := slices.Clone(content.ContentBlocks)
	blocks[len(blocks)-1].CacheControl = &schemas.CacheControl{Type: schemas.CacheControlTypeEphemeral}
	msg.Content = &schemas.ChatMessageContent{ContentBlocks: blocks}
	return msg
}

// claudePrice is in US dollars per million tokens, with what a cached token
// costs as a share of an input token.
type claudePrice struct{ in, out, cacheRead float64 }

// cacheWriteRate is what writing the five-minute cache costs, as a share of the
// input price.
const cacheWriteRate = 1.25

// price is Anthropic's list price for a prompt of the given length, which its
// model list leaves out.
// https://platform.claude.com/docs/en/about-claude/pricing (2026-12-30)
func (m claudeModel) price(promptTokens int) (claudePrice, bool) {
	switch m.family {
	case "fable", "mythos":
		switch m.version {
		case 52:
			return claudePrice{8, 40, 0.025}, true
		case 51:
			return claudePrice{10, 50, 0.025}, true
		case 50:
			return claudePrice{10, 50, 0.1}, true
		}
	case "opus":
		switch {
		case m.version == 55 || m.version == 56:
			return claudePrice{4, 20, 0.05}, true
		case m.version >= 45 && m.version <= 50:
			return claudePrice{5, 25, 0.1}, true
		case m.version >= 40 && m.version <= 41:
			return claudePrice{15, 75, 0.1}, true
		}
	case "sonnet":
		switch {
		case m.version == 55 || m.version == 56:
			return claudePrice{2, 10, 0.05}, true
		case m.version == 50:
			return claudePrice{2, 10, 0.1}, true
		case m.version >= 40 && m.version <= 46:
			return claudePrice{3, 15, 0.1}, true
		}
	case "haiku":
		switch {
		case m.version == 55 && promptTokens > 100000:
			return claudePrice{0.5, 2.5, 0.1}, true
		case m.version == 55:
			return claudePrice{0.1, 0.5, 0.1}, true
		case m.version == 45:
			return claudePrice{1, 5, 0.1}, true
		}
	}
	return claudePrice{}, false
}

// usageCost prices a chat reply. Claude's cached tokens cost less than the rest
// of the prompt that they are counted in.
func (c *Client) usageCost(provider, model string, u *schemas.BifrostLLMUsage) float64 {
	if u == nil {
		return 0
	}
	if u.Cost != nil && u.Cost.TotalCost > 0 {
		return u.Cost.TotalCost
	}
	if provider != anthropicProvider {
		return c.resolveCost(provider, model, u.PromptTokens, u.CompletionTokens)
	}
	m, _ := parseClaudeModel(model)
	price, known := m.price(u.PromptTokens)
	if set, ok := c.cfg.Load().Prices[provider+"/"+config.NormalizeModelID(provider, model)]; ok {
		price.in, price.out = set.InUSDPerMTok, set.OutUSDPerMTok
		if !known {
			price.cacheRead = 0.1
		}
	} else if !known {
		return 0
	}
	in := float64(u.PromptTokens)
	if d := u.PromptTokensDetails; d != nil {
		in += float64(d.CachedReadTokens)*(price.cacheRead-1) + float64(d.CachedWriteTokens)*(cacheWriteRate-1)
	}
	return (in*price.in + float64(u.CompletionTokens)*price.out) / 1e6
}

type supported struct {
	Supported bool `json:"supported"`
}

// applyClaudeMetadata adds what Anthropic's model list says in its own form.
func applyClaudeMetadata(pm *ProviderModel, capabilities any) {
	if m, ok := parseClaudeModel(pm.ID); ok {
		if p, ok := m.price(0); ok {
			pm.InUSDPerMTok, pm.OutUSDPerMTok = p.in, p.out
		}
	}
	raw, err := json.Marshal(capabilities)
	if err != nil {
		return
	}
	var caps struct {
		Image    *supported                 `json:"image_input"`
		PDF      *supported                 `json:"pdf_input"`
		Thinking *supported                 `json:"thinking"`
		Effort   map[string]json.RawMessage `json:"effort"`
	}
	if json.Unmarshal(raw, &caps) != nil {
		return
	}
	if caps.Image != nil {
		pm.InputModalities = []string{"text"}
		if caps.Image.Supported {
			pm.InputModalities = append(pm.InputModalities, "image")
		}
		if caps.PDF != nil && caps.PDF.Supported {
			pm.InputModalities = append(pm.InputModalities, "pdf")
		}
	}
	pm.SupportsReasoning = caps.Thinking != nil && caps.Thinking.Supported
	for _, level := range effortLadder {
		var s supported
		if json.Unmarshal(caps.Effort[level], &s) == nil && s.Supported {
			pm.SupportsReasoning = true
			pm.ReasoningEfforts = append(pm.ReasoningEfforts, level)
		}
	}
}

// refusalError reports a reply that Anthropic's safety checks stopped. What had
// been written by then is not an answer, and its tool calls must not run.
func refusalError(d *schemas.ResponsesStopDetails) error {
	msg := "Claude declined this request"
	if d != nil && d.Category != nil && *d.Category != "" {
		msg += " (" + *d.Category + ")"
	}
	return errors.New(msg + ". Rephrase it, start a new chat or choose another model.")
}
