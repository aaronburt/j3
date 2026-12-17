// Phase 0 spike: proves bifrost/core streaming, MCP tool call and cost read
// against OpenCode Go. Throwaway: delete after Phase 0.
//
// Usage: OPENCODE_API_KEY=... SPIKE_MODEL=<model id> go run ./cmd/spike
package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	bifrost "github.com/maximhq/bifrost/core"
	"github.com/maximhq/bifrost/core/schemas"
)

// account serves a single OpenCode Go key from the environment.
type account struct{ key string }

func (a *account) GetConfiguredProviders() ([]schemas.ModelProvider, error) {
	return []schemas.ModelProvider{schemas.OpencodeGo}, nil
}
func (a *account) GetKeysForProvider(ctx context.Context, p schemas.ModelProvider) ([]schemas.Key, error) {
	return []schemas.Key{{ID: "k1", Name: "k1", Value: *schemas.NewSecretVar(a.key), Models: schemas.WhiteList{"*"}, Weight: 1}}, nil
}
func (a *account) GetConfigForProvider(p schemas.ModelProvider) (*schemas.ProviderConfig, error) {
	return &schemas.ProviderConfig{
		NetworkConfig:            schemas.DefaultNetworkConfig,
		ConcurrencyAndBufferSize: schemas.DefaultConcurrencyAndBufferSize,
	}, nil
}

// catalog is a stub ModelInfoProvider with flat made-up rates, only to prove
// the ctx.CalculateCost path is wired. Real pricing is a Phase 2 decision.
type catalog struct{}

func (catalog) GetModelInfo(schemas.ModelProvider, string) *schemas.Model { return nil }
func (catalog) CalculateRequestCost(_ *schemas.BifrostContext, r *schemas.BifrostResponse) float64 {
	b := catalog{}.CalculateRequestCostBreakdown(nil, r)
	if b == nil {
		return 0
	}
	return b.TotalCost
}
func (catalog) CalculateRequestCostBreakdown(_ *schemas.BifrostContext, r *schemas.BifrostResponse) *schemas.BifrostCost {
	if r == nil || r.ChatResponse == nil || r.ChatResponse.Usage == nil {
		return nil
	}
	u := r.ChatResponse.Usage
	in, out := float64(u.PromptTokens)*1e-6, float64(u.CompletionTokens)*2e-6
	return &schemas.BifrostCost{InputCost: in, OutputCost: out, TotalCost: in + out}
}

// hook is a LLMPlugin whose PostLLMHook reads usage and cost.
type hook struct{}

func (hook) GetName() string                                                       { return "spike" }
func (hook) Cleanup() error                                                        { return nil }
func (hook) PreRequestHook(*schemas.BifrostContext, *schemas.BifrostRequest) error { return nil }
func (hook) PreLLMHook(_ *schemas.BifrostContext, r *schemas.BifrostRequest) (*schemas.BifrostRequest, *schemas.LLMPluginShortCircuit, error) {
	return r, nil, nil
}
func (hook) PostLLMHook(ctx *schemas.BifrostContext, resp *schemas.BifrostResponse, e *schemas.BifrostError) (*schemas.BifrostResponse, *schemas.BifrostError, error) {
	if resp != nil && resp.ChatResponse != nil && resp.ChatResponse.Usage != nil {
		u := resp.ChatResponse.Usage
		// For streams this fires per chunk; usage is only on the last.
		if u.TotalTokens > 0 {
			fmt.Printf("[PostLLMHook] tokens in=%d out=%d cost=$%.8f\n", u.PromptTokens, u.CompletionTokens, ctx.CalculateCost(resp))
		}
	}
	return resp, e, nil
}

func rss() string {
	b, _ := os.ReadFile("/proc/self/status")
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "VmRSS") {
			return strings.Join(strings.Fields(l)[1:], " ")
		}
	}
	return "?"
}

func must(err error, what string) {
	if err != nil {
		fmt.Println("FAIL", what+":", err)
		os.Exit(1)
	}
}

func user(s string) schemas.ChatMessage {
	return schemas.ChatMessage{Role: schemas.ChatMessageRoleUser, Content: &schemas.ChatMessageContent{ContentStr: &s}}
}

func main() {
	key, model := os.Getenv("OPENCODE_API_KEY"), os.Getenv("SPIKE_MODEL")
	if key == "" || model == "" {
		fmt.Println("need OPENCODE_API_KEY and SPIKE_MODEL")
		os.Exit(2)
	}
	client, err := bifrost.Init(context.Background(), schemas.BifrostConfig{
		Account:      &account{key},
		Logger:       bifrost.NewDefaultLogger(schemas.LogLevelWarn),
		LLMPlugins:   []schemas.LLMPlugin{hook{}},
		MCPConfig:    &schemas.MCPConfig{},
		ModelCatalog: catalog{},
	})
	must(err, "Init")
	defer client.Shutdown()
	fmt.Println("idle RSS after Init:", rss())

	newCtx := func() *schemas.BifrostContext {
		c, _ := schemas.NewBifrostContextWithTimeout(context.Background(), 90*time.Second)
		return c
	}

	// 1. Streaming.
	fmt.Println("--- streaming")
	ch, berr := client.ChatCompletionStreamRequest(newCtx(), &schemas.BifrostChatRequest{
		Provider: schemas.OpencodeGo, Model: model, Input: []schemas.ChatMessage{user("Count from 1 to 5, comma separated.")},
	})
	if berr != nil {
		must(fmt.Errorf("%+v", berr.Error), "stream start")
	}
	chunks := 0
	for c := range ch {
		if c.BifrostError != nil {
			must(fmt.Errorf("%+v", c.BifrostError.Error), "stream chunk")
		}
		if c.BifrostChatResponse == nil {
			continue
		}
		chunks++
		for _, choice := range c.BifrostChatResponse.Choices {
			if choice.ChatStreamResponseChoice != nil && choice.ChatStreamResponseChoice.Delta != nil && choice.ChatStreamResponseChoice.Delta.Content != nil {
				fmt.Print(*choice.ChatStreamResponseChoice.Delta.Content)
			}
		}
	}
	fmt.Printf("\nchunks=%d\n", chunks)

	// 2. MCP tool call (in-process registered tool), manual loop.
	fmt.Println("--- mcp tool")
	tool := schemas.ChatTool{Type: schemas.ChatToolTypeFunction, Function: &schemas.ChatToolFunction{
		Name: "echo",
		Parameters: &schemas.ToolFunctionParameters{Type: "object",
			Properties: schemas.NewOrderedMapFromPairs(schemas.KV("message", map[string]interface{}{"type": "string"})),
			Required:   []string{"message"}},
	}}
	must(client.RegisterMCPTool("echo", "Echo a message back", func(a any) (string, error) {
		return fmt.Sprintf("echoed: %v", a), nil
	}, tool), "RegisterMCPTool")
	resp, berr := client.ChatCompletionRequest(newCtx(), &schemas.BifrostChatRequest{
		Provider: schemas.OpencodeGo, Model: model,
		Input: []schemas.ChatMessage{user("Call the echo tool with message 'hello'. Do not answer in text.")},
	})
	if berr != nil {
		must(fmt.Errorf("%+v", berr.Error), "chat")
	}
	var calls []schemas.ChatAssistantMessageToolCall
	if len(resp.Choices) > 0 && resp.Choices[0].ChatNonStreamResponseChoice != nil {
		m := resp.Choices[0].ChatNonStreamResponseChoice.Message
		if m != nil && m.ChatAssistantMessage != nil {
			calls = m.ChatAssistantMessage.ToolCalls
		}
	}
	if len(calls) == 0 {
		must(fmt.Errorf("model made no tool call (tools not injected?)"), "tool call")
	}
	fmt.Printf("model tool call: %s %s\n", *calls[0].Function.Name, calls[0].Function.Arguments)
	out, berr := client.ExecuteChatMCPTool(newCtx(), &calls[0])
	if berr != nil {
		must(fmt.Errorf("%+v", berr.Error), "ExecuteChatMCPTool")
	}
	if out.Content != nil && out.Content.ContentStr != nil {
		fmt.Println("tool result:", *out.Content.ContentStr)
	}
	fmt.Println("RSS at end:", rss())
}
