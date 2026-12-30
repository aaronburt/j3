package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
)

type claudeRequest struct {
	MaxTokens int `json:"max_tokens"`
	System    json.RawMessage
	Messages  []struct {
		Role    string
		Content []map[string]any
	}
	Thinking *struct{ Type string }
	Output   *struct{ Effort string } `json:"output_config"`
}

const claudeModelList = `{"has_more":false,"data":[
{"type":"model","id":"claude-opus-5-6","display_name":"Claude Opus 5.6","created_at":"2026-12-01T00:00:00Z","max_input_tokens":1000000,"max_tokens":128000,"capabilities":{"image_input":{"supported":true},"pdf_input":{"supported":true},"thinking":{"supported":true,"types":{"adaptive":{"supported":true}}},"effort":{"supported":true,"low":{"supported":true},"medium":{"supported":true},"high":{"supported":true},"xhigh":{"supported":true},"max":{"supported":true}}}},
{"type":"model","id":"claude-haiku-4-5-20251001","display_name":"Claude Haiku 4.5","created_at":"2025-10-01T00:00:00Z","max_input_tokens":200000,"max_tokens":64000,"capabilities":{"image_input":{"supported":true},"thinking":{"supported":true},"effort":{"supported":false}}}]}`

// newClaude is a client of a stand-in for Anthropic's API, whose replies end
// with stop. The last message request is stored in the returned value.
func newClaude(t *testing.T, stop string) (*Client, *claudeRequest) {
	t.Helper()
	var last claudeRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "k" {
			t.Errorf("key %q", r.Header.Get("x-api-key"))
		}
		if r.URL.Path == "/v1/models" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, claudeModelList)
			return
		}
		last = claudeRequest{}
		if err := json.NewDecoder(r.Body).Decode(&last); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range []string{
			`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"claude-opus-5-6","content":[],"usage":{"input_tokens":10,"cache_read_input_tokens":1000,"cache_creation_input_tokens":200,"output_tokens":1}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"s"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Looking."}}`,
			`{"type":"content_block_stop","index":1}`,
			`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"t1","name":"shell_exec","input":{}}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"command\":"}}`,
			`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"ls\"}"}}`,
			`{"type":"content_block_stop","index":2}`,
			`{"type":"message_delta","delta":` + stop + `,"usage":{"output_tokens":50}}`,
			`{"type":"message_stop"}`,
		} {
			var kind struct{ Type string }
			_ = json.Unmarshal([]byte(e), &kind)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind.Type, e)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := New(context.Background(), config.NewHolder(&config.RuntimeConfig{
		Providers: map[string]config.Provider{"anthropic": {Name: "anthropic", APIKey: "k", BaseURL: srv.URL}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c, &last
}

func claudeMsg(role schemas.ChatMessageRole, s string) schemas.ChatMessage {
	return schemas.ChatMessage{Role: role, Content: &schemas.ChatMessageContent{ContentStr: &s}}
}

func claudeToolResult(id, s string) schemas.ChatMessage {
	m := claudeMsg(schemas.ChatMessageRoleTool, s)
	m.ChatToolMessage = &schemas.ChatToolMessage{ToolCallID: &id}
	return m
}

var claudeTools = []schemas.ChatTool{{Type: "function", Function: &schemas.ChatToolFunction{Name: "shell_exec", Parameters: &schemas.ToolFunctionParameters{Type: "object"}}}}

func claudeHistory(clock string, results ...string) []schemas.ChatMessage {
	msgs := []schemas.ChatMessage{
		claudeMsg(schemas.ChatMessageRoleSystem, "Be kind.\n\n"+StatusHeading+"\n"+clock),
		userMsg("hi"),
	}
	for i, r := range results {
		id := fmt.Sprint("call", i)
		msgs = append(msgs, Turn{ToolCalls: []ToolCall{{ID: id, Name: "shell_exec", Arguments: "{}"}}}.Message(), claudeToolResult(id, r))
	}
	return msgs
}

func TestClaudeTurn(t *testing.T) {
	c, _ := newClaude(t, `{"stop_reason":"tool_use"}`)
	turn, err := c.StreamTurn(context.Background(), "anthropic", "claude-opus-5-6", claudeHistory("noon"), claudeTools, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Text != "Looking." || !slices.Equal(turn.ToolCalls, []ToolCall{{ID: "t1", Name: "shell_exec", Arguments: `{"command":"ls"}`}}) {
		t.Fatalf("turn %+v", turn)
	}
	// 10 at $4, 1000 read at $0.20, 200 written at $5, 50 out at $20.
	if want := 0.00224; turn.TokensIn != 1210 || math.Abs(turn.CostUSD-want) > 1e-9 {
		t.Fatalf("in %d cost %v want %v", turn.TokensIn, turn.CostUSD, want)
	}
}

func TestClaudeRefusalIsAnError(t *testing.T) {
	c, _ := newClaude(t, `{"stop_reason":"refusal","stop_details":{"type":"refusal","category":"cyber"}}`)
	turn, err := c.StreamTurn(context.Background(), "anthropic", "claude-opus-5-6", claudeHistory("noon"), claudeTools, func(string) {})
	if err == nil || !strings.Contains(err.Error(), "declined this request (cyber)") || len(turn.ToolCalls) != 0 {
		t.Fatalf("turn %+v err %v", turn, err)
	}
}

func TestClaudeRequestLimits(t *testing.T) {
	c, last := newClaude(t, `{"stop_reason":"end_turn"}`)
	for _, tc := range []struct {
		model, effort    string
		tools            []schemas.ChatTool
		max              int
		thinking, output string
	}{
		{"claude-opus-5-6", "", claudeTools, 128000, "", ""},
		{"claude-opus-5-6", "none", nil, 128000, "adaptive", "low"},
		{"claude-sonnet-5-6", "none", nil, 128000, "adaptive", "low"},
		{"claude-sonnet-5-6", "max", claudeTools, 128000, "adaptive", "max"},
		{"claude-haiku-5-5", "none", nil, 128000, "disabled", ""},
		{"claude-fable-5-2", "high", nil, 128000, "adaptive", "high"},
		{"claude-haiku-4-5-20251001", "high", claudeTools, 64000, "", ""},
		{"claude-haiku-4-5-20251001", "high", nil, 64000, "enabled", ""},
	} {
		t.Run(tc.model+" "+tc.effort, func(t *testing.T) {
			if _, err := c.StreamTurnWithReasoning(context.Background(), "anthropic", tc.model, tc.effort, claudeHistory("noon", "out"), tc.tools, func(string) {}); err != nil {
				t.Fatal(err)
			}
			thinking, output := "", ""
			if last.Thinking != nil {
				thinking = last.Thinking.Type
			}
			if last.Output != nil {
				output = last.Output.Effort
			}
			if last.MaxTokens != tc.max || thinking != tc.thinking || output != tc.output {
				t.Fatalf("max %d thinking %q effort %q", last.MaxTokens, thinking, output)
			}
		})
	}
}

// What is marked for caching in one step must open the next step's prompt.
func TestClaudePromptCaching(t *testing.T) {
	c, last := newClaude(t, `{"stop_reason":"end_turn"}`)
	send := func(msgs []schemas.ChatMessage) claudeRequest {
		if _, err := c.StreamTurn(context.Background(), "anthropic", "claude-opus-5-6", msgs, claudeTools, func(string) {}); err != nil {
			t.Fatal(err)
		}
		return *last
	}
	history := claudeHistory("noon", "one")
	first := send(history)
	second := send(claudeHistory("one o'clock", "one", "two"))
	if *history[0].Content.ContentStr != "Be kind.\n\n"+StatusHeading+"\nnoon" || len(history) != 4 {
		t.Fatal("the caller's messages were changed")
	}
	if string(first.System) != string(second.System) || !strings.Contains(string(first.System), "cache_control") {
		t.Fatalf("system %s then %s", first.System, second.System)
	}
	n := len(first.Messages) - 1
	if text := fmt.Sprint(first.Messages[n].Content[0]["text"]); !strings.Contains(text, "noon") || !strings.HasPrefix(text, statusPreface) {
		t.Fatalf("status %q", text)
	}
	marked := first.Messages[n-1].Content[0]
	if marked["cache_control"] == nil {
		t.Fatalf("no cache mark on %v", marked)
	}
	delete(marked, "cache_control")
	before, _ := json.Marshal(first.Messages[:n])
	after, _ := json.Marshal(second.Messages[:n])
	if string(before) != string(after) {
		t.Fatalf("prefix changed:\n%s\n%s", before, after)
	}
}

func TestClaudeModels(t *testing.T) {
	c, _ := newClaude(t, `{}`)
	models, err := c.ListProviderModels(context.Background(), "anthropic", false)
	if err != nil || len(models) != 2 {
		t.Fatalf("%+v %v", models, err)
	}
	haiku, opus := models[0], models[1]
	if opus.ContextLength != 1000000 || opus.InUSDPerMTok != 4 || opus.OutUSDPerMTok != 20 || !slices.Equal(opus.InputModalities, []string{"text", "image", "pdf"}) {
		t.Fatalf("opus %+v", opus)
	}
	if !haiku.SupportsReasoning || len(haiku.ReasoningEfforts) != 0 || haiku.InUSDPerMTok != 1 {
		t.Fatalf("haiku %+v", haiku)
	}
	if got := c.TopReasoningEffort(context.Background(), "anthropic", "claude-opus-5-6"); got != "max" {
		t.Fatalf("top effort %q", got)
	}
}

func TestClaudePrices(t *testing.T) {
	c := &Client{cfg: config.NewHolder(&config.RuntimeConfig{Prices: map[string]config.Price{
		"anthropic/claude-opus-5-5": {InUSDPerMTok: 1, OutUSDPerMTok: 2},
		"anthropic/claude-new-9":    {InUSDPerMTok: 1, OutUSDPerMTok: 2},
	}})}
	usage := func(in, read int) *schemas.BifrostLLMUsage {
		return &schemas.BifrostLLMUsage{PromptTokens: in, CompletionTokens: 1000, PromptTokensDetails: &schemas.ChatPromptTokensDetails{CachedReadTokens: read}}
	}
	for _, tc := range []struct {
		model    string
		in, read int
		want     float64
	}{
		{"claude-haiku-5-5", 100000, 0, 0.0105},
		{"claude-haiku-5-5", 200000, 0, 0.1025},
		{"claude-sonnet-4-5-20250929", 1000000, 1000000, 0.315},
		{"claude-opus-5-5", 1000000, 1000000, 0.052},
		{"claude-new-9", 1000000, 1000000, 0.102},
		{"claude-new-10", 1000000, 0, 0},
	} {
		if got := c.usageCost("anthropic", tc.model, usage(tc.in, tc.read)); math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("%s: %v want %v", tc.model, got, tc.want)
		}
	}
}
