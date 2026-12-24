package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBotBlockList(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	calls := 0
	a := &Agent{Store: db, HTTPClient: &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 403, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("Please verify you are human"))}, nil
	})}}
	get := func(url string) string {
		raw, _ := json.Marshal(map[string]string{"method": "GET", "url": url})
		out, err := httpRequest(context.Background(), a, raw, "")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := get("https://www.example.com/a"); out != "blocked by bot protection: www.example.com" {
		t.Fatalf("first = %q", out)
	}
	if out := get("https://Example.com./b"); !strings.Contains(out, "bot block list") || calls != 1 {
		t.Fatalf("second = %q after %d calls", out, calls)
	}
	for _, name := range []string{"web_fetch", "web_screenshot", "browser_open"} {
		if got := a.listedSite(context.Background(), llm.ToolCall{Name: name, Arguments: `{"url":"https://example.com/c"}`}); got == "" {
			t.Errorf("%s was not refused", name)
		}
	}
	if err := db.RemoveBotBlock(context.Background(), "www.example.com"); err != nil {
		t.Fatal(err)
	}
	get("https://example.com/d")
	if calls != 2 {
		t.Fatalf("calls after removal = %d", calls)
	}
}
