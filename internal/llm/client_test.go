package llm

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/config"
)

func sse(w http.ResponseWriter, chunks ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, c := range chunks {
		fmt.Fprintf(w, "data: %s\n\n", c)
		w.(http.Flusher).Flush()
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

func newClient(t *testing.T, h http.HandlerFunc, rc *config.RuntimeConfig) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	p := rc.Providers["openai"]
	p.BaseURL = srv.URL
	rc.Providers["openai"] = p
	c, err := New(context.Background(), config.NewHolder(rc))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func baseConfig() *config.RuntimeConfig {
	return &config.RuntimeConfig{
		Providers: map[string]config.Provider{"openai": {Name: "openai", APIKey: "k"}},
		Prices: map[string]config.Price{
			"openai/m":         {InUSDPerMTok: 1, OutUSDPerMTok: 2},
			"openai/primary":   {InUSDPerMTok: 100, OutUSDPerMTok: 100},
			"openai/requested": {InUSDPerMTok: 50, OutUSDPerMTok: 50},
		},
	}
}

func TestCost(t *testing.T) {
	rc := &config.RuntimeConfig{
		Prices: map[string]config.Price{
			"opencode-go/glm-5.1": {InUSDPerMTok: 0.6, OutUSDPerMTok: 2.2},
			"openai/zero":         {},
		},
	}
	cases := []struct {
		name     string
		provider string
		model    string
		in       int
		out      int
		want     float64
	}{
		{name: "missing entry", provider: "openai", model: "m", in: 1000000, out: 1000000, want: 0},
		{name: "missing model", provider: "opencode-go", model: "other", in: 1000, out: 1000, want: 0},
		{name: "missing provider", provider: "other", model: "glm-5.1", in: 1000, out: 1000, want: 0},
		{name: "one million each", provider: "opencode-go", model: "glm-5.1", in: 1000000, out: 1000000, want: 2.8},
		{name: "mixed tokens", provider: "opencode-go", model: "glm-5.1", in: 1000000, out: 500000, want: 1.7},
		{name: "small counts", provider: "opencode-go", model: "glm-5.1", in: 1000, out: 200, want: 0.00104},
		{name: "no tokens", provider: "opencode-go", model: "glm-5.1", in: 0, out: 0, want: 0},
		{name: "zero price", provider: "openai", model: "zero", in: 1000000, out: 1000000, want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cost(rc, tc.provider, tc.model, tc.in, tc.out)
			if diff := got - tc.want; diff < -1e-12 || diff > 1e-12 {
				t.Fatalf("cost = %v want %v", got, tc.want)
			}
		})
	}
}

func userMsg(s string) schemas.ChatMessage {
	return schemas.ChatMessage{Role: schemas.ChatMessageRoleUser, Content: &schemas.ChatMessageContent{ContentStr: &s}}
}

func TestStreamTextAndUsage(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"Hel"}}]}`,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"lo"}}]}`,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":1000000,"completion_tokens":500000,"total_tokens":1500000}}`,
		)
	}, baseConfig())
	var deltas []string
	turn, err := c.StreamTurn(context.Background(), "openai", "m", []schemas.ChatMessage{userMsg("hi")}, nil, func(d string) { deltas = append(deltas, d) })
	if err != nil {
		t.Fatal(err)
	}
	if turn.Text != "Hello" || strings.Join(deltas, "|") != "Hel|lo" {
		t.Fatalf("text %q deltas %v", turn.Text, deltas)
	}
	if turn.TokensIn != 1000000 || turn.TokensOut != 500000 || turn.CostUSD != 2 {
		t.Fatalf("usage %+v", turn)
	}
}

func TestStreamPrefersReportedCost(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":1000000,"completion_tokens":500000,"total_tokens":1500000,"cost":{"total_cost":3.5}}}`,
		)
	}, baseConfig())
	turn, err := c.StreamTurn(context.Background(), "openai", "m", []schemas.ChatMessage{userMsg("hi")}, nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if turn.TokensIn != 1000000 || turn.TokensOut != 500000 || turn.CostUSD != 3.5 {
		t.Fatalf("usage %+v", turn)
	}
}

func TestStreamPricesServedModel(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":1000000,"completion_tokens":500000,"total_tokens":1500000}}`,
		)
	}, baseConfig())
	turn, err := c.StreamTurn(context.Background(), "openai", "requested", []schemas.ChatMessage{userMsg("hi")}, nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if turn.CostUSD != 2 {
		t.Fatalf("cost %v want 2", turn.CostUSD)
	}
}

func TestStreamPricesFallbackProvider(t *testing.T) {
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, `{"error":{"message":"boom","type":"server_error"}}`)
	}))
	t.Cleanup(primary.Close)
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sse(w,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"glm-5.1","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"glm-5.1","choices":[],"usage":{"prompt_tokens":1000000,"completion_tokens":500000,"total_tokens":1500000}}`,
		)
	}))
	t.Cleanup(fallback.Close)
	rc := &config.RuntimeConfig{
		Providers: map[string]config.Provider{
			"openai":      {Name: "openai", APIKey: "k1", BaseURL: primary.URL},
			"opencode-go": {Name: "opencode-go", APIKey: "k2", BaseURL: fallback.URL},
		},
		Fallbacks: []string{"opencode-go/glm-5.1"},
		Prices: map[string]config.Price{
			"opencode-go/glm-5.1":  {InUSDPerMTok: 1, OutUSDPerMTok: 2},
			"openai/primary-model": {InUSDPerMTok: 50, OutUSDPerMTok: 50},
		},
	}
	c, err := New(context.Background(), config.NewHolder(rc))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	turn, err := c.StreamTurn(context.Background(), "openai", "primary-model", []schemas.ChatMessage{userMsg("hi")}, nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if turn.Text != "ok" || turn.CostUSD != 2 {
		t.Fatalf("turn %+v", turn)
	}
}

func TestStreamToolCallAssembly(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		sse(w,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"shell_exec","arguments":""}}]}}]}`,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"command\":"}}]}}]}`,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"ls\"}"}}]}}]}`,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":1,"id":"call_b","type":"function","function":{"name":"file_read","arguments":"{}"}}]}}]}`,
			`{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		)
	}, baseConfig())
	turn, err := c.StreamTurn(context.Background(), "openai", "m", []schemas.ChatMessage{userMsg("go")}, nil, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if len(turn.ToolCalls) != 2 || turn.ToolCalls[0] != (ToolCall{ID: "call_a", Name: "shell_exec", Arguments: `{"command":"ls"}`}) || turn.ToolCalls[1].Name != "file_read" {
		t.Fatalf("%+v", turn.ToolCalls)
	}
	msg := turn.Message()
	if msg.ChatAssistantMessage == nil || len(msg.ToolCalls) != 2 || *msg.ToolCalls[0].ID != "call_a" {
		t.Fatalf("message %+v", msg)
	}
}

func TestStreamSendsTools(t *testing.T) {
	var mu sync.Mutex
	var body string
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 1<<16)
		n, _ := r.Body.Read(b)
		mu.Lock()
		body = string(b[:n])
		mu.Unlock()
		sse(w, `{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`)
	}, baseConfig())
	tools := []schemas.ChatTool{{Type: schemas.ChatToolTypeFunction, Function: &schemas.ChatToolFunction{Name: "probe_tool"}}}
	if _, err := c.StreamTurn(context.Background(), "openai", "m", []schemas.ChatMessage{userMsg("x")}, tools, func(string) {}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(body, "probe_tool") {
		t.Fatalf("tools not sent: %s", body)
	}
}

func TestStreamSendsReasoningEffort(t *testing.T) {
	var mu sync.Mutex
	var body string
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		b := make([]byte, 1<<16)
		n, _ := r.Body.Read(b)
		mu.Lock()
		body = string(b[:n])
		mu.Unlock()
		sse(w, `{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}]}`)
	}, baseConfig())
	if _, err := c.StreamTurnWithReasoning(context.Background(), "openai", "m", "high", []schemas.ChatMessage{userMsg("x")}, nil, func(string) {}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(body, "reasoning") || !strings.Contains(body, "high") {
		t.Fatalf("reasoning effort not sent: %s", body)
	}
}

func TestSyncProvidersUpdatesAndRemoves(t *testing.T) {
	var mu sync.Mutex
	hitsA, hitsB := 0, 0
	var authB string
	chunk := func(text string) string {
		return `{"id":"1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"` + text + `"},"finish_reason":"stop"}]}`
	}
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hitsA++
		mu.Unlock()
		sse(w, chunk("from-a"))
	}))
	defer srvA.Close()
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hitsB++
		authB = r.Header.Get("Authorization")
		mu.Unlock()
		sse(w, chunk("from-b"))
	}))
	defer srvB.Close()

	rc := &config.RuntimeConfig{
		Providers: map[string]config.Provider{
			"openai": {Name: "openai", APIKey: "old-key", BaseURL: srvA.URL},
		},
		DefaultProvider: "openai",
		DefaultModel:    "m",
	}
	holder := config.NewHolder(rc)
	c, err := New(context.Background(), holder)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)

	turn, err := c.StreamTurn(context.Background(), "openai", "m", []schemas.ChatMessage{userMsg("hi")}, nil, func(string) {})
	if err != nil || turn.Text != "from-a" {
		t.Fatalf("first turn %+v %v", turn, err)
	}

	next := &config.RuntimeConfig{
		Providers: map[string]config.Provider{
			"openai": {Name: "openai", APIKey: "new-key", BaseURL: srvB.URL},
			"gemini": {Name: "gemini", APIKey: "gem-key"},
		},
		DefaultProvider: "openai",
		DefaultModel:    "m",
	}
	holder.Store(next)
	if err := c.SyncProviders(next); err != nil {
		t.Fatal(err)
	}
	turn, err = c.StreamTurn(context.Background(), "openai", "m", []schemas.ChatMessage{userMsg("hi")}, nil, func(string) {})
	if err != nil || turn.Text != "from-b" {
		t.Fatalf("second turn %+v %v", turn, err)
	}
	mu.Lock()
	if hitsA != 1 || hitsB != 1 || !strings.Contains(authB, "new-key") {
		t.Fatalf("hitsA=%d hitsB=%d auth=%q", hitsA, hitsB, authB)
	}
	mu.Unlock()

	providers, err := c.b.GetConfiguredProviders()
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(providers))
	for i, p := range providers {
		names[i] = string(p)
	}
	if !slices.Contains(names, "openai") || !slices.Contains(names, "gemini") {
		t.Fatalf("providers %v", names)
	}

	next2 := &config.RuntimeConfig{Providers: map[string]config.Provider{
		"gemini": {Name: "gemini", APIKey: "gem-key"},
	}}
	holder.Store(next2)
	if err := c.SyncProviders(next2); err != nil {
		t.Fatal(err)
	}
	if err := c.SyncProviders(next2); err != nil {
		t.Fatalf("idempotent sync: %v", err)
	}
	providers, err = c.b.GetConfiguredProviders()
	if err != nil {
		t.Fatal(err)
	}
	if len(providers) != 1 || providers[0] != schemas.Gemini {
		t.Fatalf("providers after removal %v", providers)
	}
	if err := c.SyncProviders(nil); err == nil {
		t.Fatal("nil config accepted")
	}
}

func TestProviderErrors(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"bad key","type":"invalid_request_error"}}`)
	}, baseConfig())
	if _, err := c.StreamTurn(context.Background(), "openai", "m", []schemas.ChatMessage{userMsg("x")}, nil, func(string) {}); err == nil {
		t.Error("expected provider error")
	}
	if _, err := c.StreamTurn(context.Background(), "nope", "m", nil, nil, func(string) {}); err == nil {
		t.Error("expected unconfigured provider error")
	}
}
