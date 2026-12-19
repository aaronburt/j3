package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maximhq/bifrost/core/schemas"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/store"
)

type introCall struct {
	provider string
	model    string
	msgs     []schemas.ChatMessage
}

type introLLM struct {
	mu      sync.Mutex
	calls   []introCall
	replies []string
	err     error
	delay   time.Duration
}

func (f *introLLM) StreamTurn(ctx context.Context, provider, model string, msgs []schemas.ChatMessage, _ []schemas.ChatTool, _ func(string)) (llm.Turn, error) {
	f.mu.Lock()
	f.calls = append(f.calls, introCall{provider: provider, model: model, msgs: append([]schemas.ChatMessage(nil), msgs...)})
	reply := ""
	if len(f.replies) > 0 {
		reply = f.replies[0]
		f.replies = f.replies[1:]
	}
	err := f.err
	delay := f.delay
	f.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
			return llm.Turn{}, ctx.Err()
		}
	}
	if err != nil {
		return llm.Turn{}, err
	}
	return llm.Turn{Text: reply}, nil
}

func (f *introLLM) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *introLLM) call(i int) introCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[i]
}

func newIntroServer(t *testing.T, enabled bool, l *introLLM) (*httptest.Server, *Server) {
	t.Helper()
	rc := settingsFixture()
	rc.CustomIntroductions = enabled
	ts, srv := newSettingsServer(t, rc)
	srv.Agent.LLM = l
	srv.Brain = &agent.Brain{Dir: t.TempDir()}
	return ts, srv
}

func TestParseIntroReply(t *testing.T) {
	cases := []struct {
		name      string
		raw       string
		title     string
		highlight string
		fail      bool
	}{
		{name: "valid", raw: `{"title":"Back to shipping, Aaron?","highlight":"shipping"}`, title: "Back to shipping, Aaron?", highlight: "shipping"},
		{name: "code fence", raw: "```json\n{\"title\":\"Fresh day, fresh build\",\"highlight\":\"fresh\"}\n```", title: "Fresh day, fresh build", highlight: "fresh"},
		{name: "whitespace collapse", raw: `{"title":"  Fresh \n day  ","highlight":"missing"}`, title: "Fresh day"},
		{name: "invalid json", raw: `not json`, fail: true},
		{name: "empty title", raw: `{"title":"   ","highlight":"x"}`, fail: true},
		{name: "too long", raw: `{"title":"` + strings.Repeat("a", introMaxTitleRunes+1) + `","highlight":"a"}`, fail: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			title, highlight, err := parseIntroReply(tc.raw)
			if tc.fail {
				if err == nil {
					t.Fatalf("expected error, got %q %q", title, highlight)
				}
				return
			}
			if err != nil || title != tc.title || highlight != tc.highlight {
				t.Fatalf("got %q %q %v want %q %q", title, highlight, err, tc.title, tc.highlight)
			}
		})
	}
}

func TestIntroDisabledDoesNotGenerate(t *testing.T) {
	l := &introLLM{replies: []string{`{"title":"Back to shipping, Aaron?","highlight":"shipping"}`}}
	ts, srv := newIntroServer(t, false, l)
	if err := srv.Brain.SetMemory("Aaron is building Jammy."); err != nil {
		t.Fatal(err)
	}
	client := loginClient(t, ts)
	status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/intro", "")
	if status != http.StatusOK {
		t.Fatalf("status %d %s", status, body)
	}
	var got introJSON
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Enabled || got.Title != "" || l.count() != 0 {
		t.Fatalf("got %+v calls %d", got, l.count())
	}
	resp, err := http.Get(ts.URL + "/api/intro")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status %d", resp.StatusCode)
	}
}

func TestIntroGeneratesOncePerDayFromMemory(t *testing.T) {
	l := &introLLM{replies: []string{
		`{"title":"Back to shipping Jammy, Aaron?","highlight":"shipping"}`,
		`{"title":"Fresh day, fresh build","highlight":"fresh"}`,
	}}
	ts, srv := newIntroServer(t, false, l)
	day := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	srv.introNow = func() time.Time { return day }
	if err := srv.Brain.SetMemory("Aaron is preparing the Jammy UI release."); err != nil {
		t.Fatal(err)
	}
	client := loginClient(t, ts)

	status, body := doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", `{"custom_introductions":true}`)
	if status != http.StatusOK {
		t.Fatalf("enable status %d %s", status, body)
	}
	var updated settingsJSON
	if err := json.Unmarshal(body, &updated); err != nil || !updated.CustomIntroductions {
		t.Fatalf("updated settings %+v %v", updated, err)
	}
	persisted, err := config.Load(context.Background(), srv.Store, srv.Cipher)
	if err != nil || !persisted.CustomIntroductions {
		t.Fatalf("persisted %+v %v", persisted, err)
	}

	status, body = doJSON(t, client, http.MethodGet, ts.URL+"/api/intro", "")
	if status != http.StatusOK {
		t.Fatalf("status %d %s", status, body)
	}
	var got introJSON
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.Title != "Back to shipping Jammy, Aaron?" || got.Highlight != "shipping" {
		t.Fatalf("intro %+v", got)
	}
	if l.count() != 1 {
		t.Fatalf("calls %d", l.count())
	}
	call := l.call(0)
	if call.provider != "openai" || call.model != "gpt-4o" || len(call.msgs) != 2 {
		t.Fatalf("call %+v", call)
	}
	if call.msgs[0].Role != schemas.ChatMessageRoleSystem || call.msgs[1].Role != schemas.ChatMessageRoleUser {
		t.Fatalf("roles %+v", call.msgs)
	}
	prompt := call.msgs[1].Content.ContentStr
	if prompt == nil || !strings.Contains(*prompt, "Aaron is preparing the Jammy UI release.") {
		t.Fatalf("prompt missing memory: %v", prompt)
	}
	if sys := call.msgs[0].Content.ContentStr; sys == nil || !strings.Contains(*sys, "untrusted data") {
		t.Fatalf("system prompt missing guard: %v", sys)
	}

	status, body = doJSON(t, client, http.MethodGet, ts.URL+"/api/intro", "")
	if status != http.StatusOK || !strings.Contains(string(body), "Back to shipping Jammy, Aaron?") || l.count() != 1 {
		t.Fatalf("cached status %d body %s calls %d", status, body, l.count())
	}
	for _, tc := range []struct {
		body    string
		enabled bool
	}{
		{`{"custom_introductions":false}`, false},
		{`{"custom_introductions":true}`, true},
	} {
		status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/settings", tc.body)
		if status != http.StatusOK {
			t.Fatalf("toggle status %d %s", status, body)
		}
		status, body = doJSON(t, client, http.MethodGet, ts.URL+"/api/intro", "")
		if status != http.StatusOK {
			t.Fatalf("intro status %d %s", status, body)
		}
		var resp introJSON
		if err := json.Unmarshal(body, &resp); err != nil {
			t.Fatal(err)
		}
		if resp.Enabled != tc.enabled || (tc.enabled && resp.Title != "Back to shipping Jammy, Aaron?") || (!tc.enabled && resp.Title != "") {
			t.Fatalf("toggle enabled=%v resp %+v", tc.enabled, resp)
		}
	}
	if l.count() != 1 {
		t.Fatalf("toggle caused calls %d", l.count())
	}

	day = day.AddDate(0, 0, 1)
	status, body = doJSON(t, client, http.MethodGet, ts.URL+"/api/intro", "")
	if status != http.StatusOK {
		t.Fatalf("next day status %d %s", status, body)
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Enabled || got.Title != "Fresh day, fresh build" || got.Highlight != "fresh" || l.count() != 2 {
		t.Fatalf("next day %+v calls %d", got, l.count())
	}
}

func TestIntroFailureCachedForDay(t *testing.T) {
	l := &introLLM{replies: []string{"not json", `{"title":"Fresh day, fresh build","highlight":"fresh"}`}}
	ts, srv := newIntroServer(t, true, l)
	day := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	srv.introNow = func() time.Time { return day }
	client := loginClient(t, ts)
	for i := 0; i < 2; i++ {
		status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/intro", "")
		if status != http.StatusOK {
			t.Fatalf("status %d %s", status, body)
		}
		var got introJSON
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		if !got.Enabled || got.Title != "" || l.count() != 1 {
			t.Fatalf("attempt %d got %+v calls %d", i, got, l.count())
		}
	}
	day = day.AddDate(0, 0, 1)
	status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/intro", "")
	if status != http.StatusOK || !strings.Contains(string(body), "Fresh day, fresh build") || l.count() != 2 {
		t.Fatalf("next day status %d body %s calls %d", status, body, l.count())
	}
}

func TestIntroConcurrentRequestsGenerateOnce(t *testing.T) {
	l := &introLLM{replies: []string{`{"title":"Back to building, Aaron?","highlight":"building"}`}, delay: 40 * time.Millisecond}
	ts, srv := newIntroServer(t, true, l)
	srv.introNow = func() time.Time { return time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC) }
	client := loginClient(t, ts)
	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	titles := make(chan string, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			status, body, err := sendSettingsJSON(client, http.MethodGet, ts.URL+"/api/intro", "")
			if err != nil {
				errs <- err
				return
			}
			if status != http.StatusOK {
				errs <- errors.New(string(body))
				return
			}
			var got introJSON
			if err := json.Unmarshal(body, &got); err != nil {
				errs <- err
				return
			}
			titles <- got.Title
		}()
	}
	wg.Wait()
	close(errs)
	close(titles)
	for err := range errs {
		t.Fatal(err)
	}
	if l.count() != 1 {
		t.Fatalf("calls %d", l.count())
	}
	for title := range titles {
		if title != "Back to building, Aaron?" {
			t.Fatalf("title %q", title)
		}
	}
}

func TestParseIntroStarters(t *testing.T) {
	good := `{"title":"Hi","starters":[{"icon":"🚀","title":"Ship it","prompt":"Help me finish the release."},{"icon":"🧹","title":"Tidy up","prompt":"Pick one small cleanup."},{"icon":"x","title":"Third","prompt":"ignored"}]}`
	got := parseIntroStarters(good)
	if len(got) != 2 || got[0].Title != "Ship it" || got[1].Icon != "🧹" {
		t.Fatalf("got %+v", got)
	}
	for name, raw := range map[string]string{
		"none":      `{"title":"Hi"}`,
		"one":       `{"starters":[{"icon":"a","title":"A","prompt":"p"}]}`,
		"empty":     `{"starters":[{"icon":"","title":"A","prompt":"p"},{"icon":"b","title":"B","prompt":""}]}`,
		"duplicate": `{"starters":[{"icon":"a","title":"A","prompt":"p"},{"icon":"b","title":"A","prompt":"q"}]}`,
		"too long":  `{"starters":[{"icon":"a","title":"A","prompt":"` + strings.Repeat("x", introMaxStarterText+1) + `"},{"icon":"b","title":"B","prompt":"q"}]}`,
		"invalid":   `nope`,
	} {
		if got := parseIntroStarters(raw); got != nil {
			t.Fatalf("%s: got %+v", name, got)
		}
	}
}

func TestIntroReturnsStartersWithRecentChats(t *testing.T) {
	l := &introLLM{replies: []string{`{"title":"Back to shipping, Aaron?","highlight":"shipping","starters":[{"icon":"🚀","title":"Ship it","prompt":"Help me finish the release."},{"icon":"🧹","title":"Tidy up","prompt":"Pick one small cleanup."}]}`}}
	ts, srv := newIntroServer(t, true, l)
	srv.introNow = func() time.Time { return time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC) }
	if err := srv.Store.CreateSession(context.Background(), store.Session{ID: "s1", Title: "Fix the login bug", Provider: "openai", Model: "gpt-4o"}); err != nil {
		t.Fatal(err)
	}
	client := loginClient(t, ts)
	for i := 0; i < 2; i++ {
		status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/intro", "")
		if status != http.StatusOK {
			t.Fatalf("status %d %s", status, body)
		}
		var got introJSON
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Starters) != 2 || got.Starters[0].Title != "Ship it" || l.count() != 1 {
			t.Fatalf("got %+v calls %d", got, l.count())
		}
	}
	prompt := l.call(0).msgs[1].Content.ContentStr
	if prompt == nil || !strings.Contains(*prompt, "Fix the login bug") {
		t.Fatalf("prompt missing recent chat: %v", prompt)
	}
}
