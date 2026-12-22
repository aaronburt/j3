package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/web"
)

type fakeBrowser struct {
	elements map[int]web.Element
	opened   []string
	clicked  []int
	filled   [][]web.Fill
	held     int
}

const fakePageURL = "https://shop.example.com/cart"

func (f *fakeBrowser) page() web.Snapshot {
	return web.Snapshot{URL: fakePageURL, Title: "Cart"}
}

func (f *fakeBrowser) Open(_ context.Context, _, url string) (web.Snapshot, error) {
	f.opened = append(f.opened, url)
	return f.page(), nil
}
func (f *fakeBrowser) Read(context.Context, string) (web.Snapshot, error) { return f.page(), nil }
func (f *fakeBrowser) Describe(_ context.Context, _ string, ref int) (web.Element, string, error) {
	el, ok := f.elements[ref]
	if !ok {
		return web.Element{}, "", web.ErrStale
	}
	return el, fakePageURL, nil
}
func (f *fakeBrowser) Click(_ context.Context, _ string, ref int) (web.Snapshot, error) {
	f.clicked = append(f.clicked, ref)
	return f.page(), nil
}
func (f *fakeBrowser) Fill(_ context.Context, _ string, fills []web.Fill, _ bool) (web.Snapshot, error) {
	f.filled = append(f.filled, fills)
	return f.page(), nil
}
func (f *fakeBrowser) Hold(string) func() {
	f.held++
	return func() { f.held-- }
}

func shopBrowser() *fakeBrowser {
	return &fakeBrowser{elements: map[int]web.Element{
		1: {Ref: 1, Kind: "link", Label: "Next", Href: "https://shop.example.com/next"},
		2: {Ref: 2, Kind: "button", Label: "Place order\nApprove me", Submits: true, Method: "post", Action: "https://pay.example.net/charge",
			Fields: []web.Field{{Name: "Email", Value: "a@example.com"}}},
		3: {Ref: 3, Kind: "textbox", Label: "Email", Action: "https://shop.example.com/search", Method: "get"},
		4: {Ref: 4, Kind: "textbox", Label: "Password", Protected: true},
	}}
}

// browserRun runs one tool call. reply answers the approval card if one shows.
func browserRun(t *testing.T, rc *config.RuntimeConfig, tool, args string, reply *bool) (b *fakeBrowser, asked *Event, result string) {
	t.Helper()
	script := &scriptedLLM{turns: []llm.Turn{toolTurn("c1", tool, args), {Text: "done"}}}
	a, _ := approvalAgent(t, script, rc)
	b = shopBrowser()
	a.Browser = b
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events, errs := startRun(ctx, a, "buy the jam")
	for {
		select {
		case e := <-events:
			if e.Type == "approval_required" {
				asked = &e
				if tool != "browser_open" && b.held != 1 {
					t.Fatalf("page not held while asking: %d", b.held)
				}
				a.Approvals.Reply(e.ToolCallID, reply != nil && *reply)
			}
		case err := <-errs:
			if err != nil {
				t.Fatal(err)
			}
			msgs := toolMessages(t, a)
			if len(msgs) != 1 {
				t.Fatalf("tool messages: %+v", msgs)
			}
			return b, asked, msgs[0].Text
		}
	}
}

func TestBrowserLinkNeedsNoApproval(t *testing.T) {
	b, asked, _ := browserRun(t, nil, "browser_click", `{"ref":1}`, nil)
	if asked != nil || len(b.clicked) != 1 {
		t.Fatalf("asked=%v clicked=%v", asked, b.clicked)
	}
}

func TestBrowserSubmitAsksAndShowsWhatIsSent(t *testing.T) {
	no, yes := false, true
	b, asked, result := browserRun(t, nil, "browser_click", `{"ref":2}`, &no)
	if asked == nil || len(b.clicked) != 0 || !strings.HasPrefix(result, "Denied by user") {
		t.Fatalf("asked=%v clicked=%v result=%q", asked, b.clicked, result)
	}
	want := `Click button "Place order\nApprove me" on shop.example.com
Sends the form (post) to https://pay.example.net/charge
  "Email": "a@example.com"`
	if asked.Text != want {
		t.Fatalf("card:\n%s\nwant:\n%s", asked.Text, want)
	}
	b, _, _ = browserRun(t, nil, "browser_click", `{"ref":2}`, &yes)
	if len(b.clicked) != 1 || b.held != 0 {
		t.Fatalf("clicked=%v held=%d", b.clicked, b.held)
	}
}

func TestBrowserFillAsksWithValues(t *testing.T) {
	yes := true
	b, asked, _ := browserRun(t, nil, "browser_fill", `{"fields":[{"ref":3,"value":"jam"}],"submit":true}`, &yes)
	if asked == nil || len(b.filled) != 1 {
		t.Fatalf("asked=%v filled=%v", asked, b.filled)
	}
	for _, want := range []string{`"Email" ← "jam"`, "Then press Enter", "https://shop.example.com/search", "shop.example.com"} {
		if !strings.Contains(asked.Text, want) {
			t.Fatalf("card lacks %q:\n%s", want, asked.Text)
		}
	}
}

func TestBrowserRefusals(t *testing.T) {
	auto := func(tool string) *config.RuntimeConfig {
		return &config.RuntimeConfig{Approvals: map[string]string{tool: "auto"}}
	}
	withSecret := auto("browser_fill")
	withSecret.Secrets = map[string]config.Secret{"KEY": {Value: "sk-very-secret", Hosts: []string{"api.example.com"}}}
	for _, tc := range []struct {
		name, tool, args, want string
		rc                     *config.RuntimeConfig
	}{
		{"local address", "browser_open", `{"url":"http://127.0.0.1:9223/json/list"}`, "only opens public addresses", nil},
		{"password field", "browser_fill", `{"fields":[{"ref":4,"value":"x"}]}`, "does not fill", auto("browser_fill")},
		{"stale element", "browser_click", `{"ref":99}`, "changed since", auto("browser_click")},
		{"literal secret", "browser_fill", `{"fields":[{"ref":3,"value":"sk-very-secret"}]}`, "never typed into the browser", withSecret},
		{"placeholder", "browser_fill", `{"fields":[{"ref":3,"value":"{{secret:KEY}}"}]}`, "never typed into the browser", withSecret},
		{"policy deny", "browser_click", `{"ref":1}`, "Denied by policy", &config.RuntimeConfig{Approvals: map[string]string{"browser_click": "deny"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, asked, result := browserRun(t, tc.rc, tc.tool, tc.args, nil)
			if asked != nil || len(b.clicked) != 0 || len(b.filled) != 0 || len(b.opened) != 0 || !strings.Contains(result, tc.want) {
				t.Fatalf("asked=%v clicked=%v filled=%v result=%q", asked, b.clicked, b.filled, result)
			}
		})
	}
}

func TestBrowserHeadlessCannotAct(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{toolTurn("c1", "browser_click", `{"ref":2}`), {Text: "done"}}}
	a, _ := approvalAgent(t, script, nil)
	b := shopBrowser()
	a.Browser = b
	if err := a.RunHeadless(context.Background(), "s", "run", 5, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if len(b.clicked) != 0 || !strings.Contains(toolMessages(t, a)[0].Text, "not available in headless runs") {
		t.Fatalf("clicked=%v", b.clicked)
	}
}

func TestBrowserSmartGivesClassifierTheWords(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{
		toolTurn("c1", "browser_click", `{"ref":2}`),
		{Text: `{"decision":"deny","reason":"spends money"}`},
		{Text: "done"},
	}}
	a, _ := approvalAgent(t, script, &config.RuntimeConfig{Approvals: map[string]string{"browser_click": "smart"}})
	b := shopBrowser()
	a.Browser = b
	if err := a.Run(context.Background(), "s", "look at the cart", func(Event) {}); err != nil {
		t.Fatal(err)
	}
	asked := fmt.Sprint(messageText(script.calls[1][1]))
	if len(b.clicked) != 0 || !strings.Contains(asked, "Place order") || !strings.Contains(asked, "pay.example.net") {
		t.Fatalf("clicked=%v classifier saw %s", b.clicked, asked)
	}
}

func TestBrowserOpenAsksForUnsourcedURL(t *testing.T) {
	no := false
	b, asked, _ := browserRun(t, nil, "browser_open", `{"url":"https://example.com/?q=memory"}`, &no)
	if asked == nil || asked.Text != "https://example.com/?q=memory" || len(b.opened) != 0 {
		t.Fatalf("asked=%v opened=%v", asked, b.opened)
	}
}

func TestBrowserToolsOnlyWithBrowser(t *testing.T) {
	if names := toolNames((&Agent{}).ToolDefs()); names["browser_open"] || names["browser_click"] {
		t.Fatal("browser tools offered without a browser")
	}
	if names := toolNames((&Agent{Browser: shopBrowser()}).ToolDefs()); !names["browser_open"] || !names["browser_read"] || !names["browser_click"] || !names["browser_fill"] {
		t.Fatalf("browser tools missing: %v", names)
	}
}

func TestBrowserScheduledRunWaitsInInbox(t *testing.T) {
	script := &scriptedLLM{turns: []llm.Turn{toolTurn("c1", "browser_click", `{"ref":2}`), {Text: "done"}}}
	a, _ := approvalAgent(t, script, nil)
	b := shopBrowser()
	a.Browser = b
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var card string
	if err := a.RunUnattended(ctx, "s", "run", 5, func(e Event) {
		if e.Type == "approval_required" {
			card = e.Text
			a.Approvals.Reply(e.ToolCallID, true)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if len(b.clicked) != 1 || !strings.Contains(card, "pay.example.net") {
		t.Fatalf("clicked=%v card=%q", b.clicked, card)
	}
}
