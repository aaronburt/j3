package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/store"
)

func getActivity(t *testing.T, c *http.Client, url string) activityPageJSON {
	t.Helper()
	res, err := c.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d", url, res.StatusCode)
	}
	var page activityPageJSON
	if err := json.NewDecoder(res.Body).Decode(&page); err != nil {
		t.Fatal(err)
	}
	return page
}

func seedActivity(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := context.Background()
	session := func(id, title, parent string) {
		if err := st.CreateSession(ctx, store.Session{ID: id, Title: title, Provider: "p", Model: "m", ParentID: parent}); err != nil {
			t.Fatal(err)
		}
	}
	add := func(m store.Message) {
		if _, err := st.AddMessage(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	calls := func(sid string, cost float64, pairs ...string) {
		var list []string
		for i := 0; i < len(pairs); i += 3 {
			args, _ := json.Marshal(pairs[i+2])
			list = append(list, `{"id":"`+pairs[i]+`","type":"function","function":{"name":"`+pairs[i+1]+`","arguments":`+string(args)+`}}`)
		}
		add(store.Message{SessionID: sid, Role: "assistant", CostUSD: cost, PayloadJSON: `{"role":"assistant","tool_calls":[` + strings.Join(list, ",") + `]}`})
	}
	result := func(sid, id, text string) {
		add(store.Message{SessionID: sid, Role: "tool", ToolCallID: id, Text: text})
	}

	session("chat", "Fix the build", "")
	add(store.Message{SessionID: "chat", Role: "user", Text: "please fix it"})
	calls("chat", 0.25, "c1", "shell_exec", `{"command":"go test ./..."}`, "c2", "web_fetch", `{"url":"https://example.com"}`)
	result("chat", "c1", "FAIL\n[exit 1]")
	result("chat", "c2", "Denied by user")
	// The provider reuses a call id in a later turn.
	calls("chat", 0, "c1", "file_read", `{"path":"go.mod"}`)
	result("chat", "c1", "module x")
	add(store.Message{SessionID: "chat", Role: "assistant", Text: "done", PayloadJSON: `{"role":"assistant"}`})

	session("cron", "[cron] Morning brief", "")
	add(store.Message{SessionID: "cron", Role: "user", Text: "summarise\nthe news"})
	calls("cron", 0, "k1", "web_search", `{"query":"news"}`)
	session("sub", "[subagent] dig", "cron")
	calls("sub", 0, "s1", "memory_read", `{}`)

	if err := st.LogEgress(ctx, "workspace", "evil.example", "CONNECT", false); err != nil {
		t.Fatal(err)
	}
	if err := st.LogEgress(ctx, "browser", "example.com", "CONNECT", true); err != nil {
		t.Fatal(err)
	}
}

func summaries(entries []activityEntryJSON) string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Type+":"+e.Tool+":"+e.Status)
	}
	return strings.Join(out, " ")
}

func TestActivityFeed(t *testing.T) {
	ts, _, st := newTestServerWithStore(t, &fakeLLM{})
	seedActivity(t, st)
	c := loginClient(t, ts)

	page := getActivity(t, c, ts.URL+"/api/activity")
	if len(page.Entries) != 8 || page.Next != "" {
		t.Fatalf("all: %s next=%q", summaries(page.Entries), page.Next)
	}
	if got := page.Last24h; got == nil || *got != (activityStatsJSON{Actions: 5, Problems: 1, ScheduledRuns: 1, Blocked: 1, CostUSD: 0.25}) {
		t.Errorf("stats %+v", got)
	}
	byTool := map[string]activityEntryJSON{}
	for _, e := range page.Entries {
		byTool[e.Tool] = e
	}
	if e := byTool["shell_exec"]; e.Status != "failed" || e.Summary != "go test ./..." || e.Session != "Fix the build" || e.Scheduled {
		t.Errorf("shell_exec %+v", e)
	}
	if e := byTool["web_fetch"]; e.Status != "denied" {
		t.Errorf("web_fetch %+v", e)
	}
	// The reused call id resolves to the result of its own turn.
	if e := byTool["file_read"]; e.Result != "module x" || e.Status != "ok" {
		t.Errorf("file_read %+v", e)
	}
	if e := byTool["web_search"]; e.Status != "pending" || !e.Scheduled {
		t.Errorf("web_search %+v", e)
	}
	if e := byTool["memory_read"]; !e.Scheduled {
		t.Errorf("subagent of a scheduled run is not marked scheduled: %+v", e)
	}

	for kind, want := range map[string]string{
		"actions":   "tool:memory_read:pending tool:web_search:pending run::started tool:file_read:ok tool:web_fetch:denied tool:shell_exec:failed",
		"scheduled": "tool:memory_read:pending tool:web_search:pending run::started",
		"problems":  "tool:web_fetch:denied tool:shell_exec:failed network::blocked",
		"network":   "network::allowed network::blocked",
	} {
		got := summaries(getActivity(t, c, ts.URL+"/api/activity?kind="+kind).Entries)
		// Rows written within one second can interleave either way.
		if kind == "problems" {
			if len(strings.Fields(got)) != 3 || !strings.Contains(got, "network::blocked") || !strings.Contains(got, "tool:web_fetch:denied tool:shell_exec:failed") {
				t.Errorf("%s: %s", kind, got)
			}
		} else if got != want {
			t.Errorf("%s: got %s want %s", kind, got, want)
		}
	}
}

func TestActivityPaging(t *testing.T) {
	ts, _, st := newTestServerWithStore(t, &fakeLLM{})
	seedActivity(t, st)
	c := loginClient(t, ts)

	all := getActivity(t, c, ts.URL+"/api/activity").Entries
	var got []activityEntryJSON
	cursor := ""
	for range 20 {
		page := getActivity(t, c, ts.URL+"/api/activity?limit=1&before="+cursor)
		if cursor != "" && page.Last24h != nil {
			t.Error("stats repeated on a later page")
		}
		got = append(got, page.Entries...)
		if cursor = page.Next; cursor == "" {
			break
		}
	}
	seen := map[string]bool{}
	for _, e := range got {
		if seen[e.ID] {
			t.Errorf("entry %s repeated", e.ID)
		}
		seen[e.ID] = true
	}
	if len(got) != len(all) {
		t.Fatalf("paged %d entries, want %d", len(got), len(all))
	}
}

func TestActivityRejectsBadInputAndRequiresAuth(t *testing.T) {
	ts, _, _ := newTestServerWithStore(t, &fakeLLM{})
	res, err := http.Get(ts.URL + "/api/activity")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Errorf("unauthenticated: %d", res.StatusCode)
	}
	c := loginClient(t, ts)
	for _, q := range []string{"kind=nope", "limit=0", "before=abc", "before=1", "before=-1.2"} {
		res, err := c.Get(ts.URL + "/api/activity?" + q)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", q, res.StatusCode)
		}
	}
}
