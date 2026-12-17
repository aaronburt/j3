package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/aaronburt/j3/internal/agent"
)

func postDomain(t *testing.T, client *http.Client, ts *httptest.Server, domain string) *http.Response {
	t.Helper()
	body, err := json.Marshal(map[string]string{"domain": domain})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Post(ts.URL+"/api/egress/allowlist", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestEgressAllowlistAPI(t *testing.T) {
	ts, srv := newTestServer(t, &fakeLLM{})
	client := loginClient(t, ts)

	resp := postDomain(t, client, ts, " Example.COM ")
	var added allowEntryJSON
	if err := json.NewDecoder(resp.Body).Decode(&added); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || added.Domain != "example.com" || added.AddedBy != "you" {
		t.Fatalf("%d %+v", resp.StatusCode, added)
	}
	if !srv.Allow.Allowed("example.com") {
		t.Fatal("allowlist did not pick up added domain")
	}

	resp = postDomain(t, client, ts, "*.Example.org")
	var wildcard allowEntryJSON
	if err := json.NewDecoder(resp.Body).Decode(&wildcard); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || wildcard.Domain != "*.example.org" {
		t.Fatalf("%d %+v", resp.StatusCode, wildcard)
	}
	if !srv.Allow.Allowed("sub.example.org") {
		t.Fatal("allowlist did not pick up wildcard domain")
	}

	list, err := client.Get(ts.URL + "/api/egress/allowlist")
	if err != nil {
		t.Fatal(err)
	}
	var entries []allowEntryJSON
	if err := json.NewDecoder(list.Body).Decode(&entries); err != nil {
		t.Fatal(err)
	}
	list.Body.Close()
	if list.StatusCode != http.StatusOK || len(entries) != 2 || entries[0] != (allowEntryJSON{"*.example.org", "you"}) || entries[1] != (allowEntryJSON{"example.com", "you"}) {
		t.Fatalf("%d %+v", list.StatusCode, entries)
	}

	req, err := http.NewRequest(http.MethodDelete, ts.URL+"/api/egress/allowlist/%2A.example.org", nil)
	if err != nil {
		t.Fatal(err)
	}
	del, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	del.Body.Close()
	if del.StatusCode != http.StatusNoContent {
		t.Fatalf("delete wildcard: %d", del.StatusCode)
	}
	if srv.Allow.Allowed("sub.example.org") {
		t.Fatal("allowlist did not remove wildcard domain")
	}

	req, err = http.NewRequest(http.MethodDelete, ts.URL+"/api/egress/allowlist/example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	del, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	del.Body.Close()
	if del.StatusCode != http.StatusNoContent || srv.Allow.Allowed("example.com") {
		t.Fatalf("delete: %d", del.StatusCode)
	}

	list, err = client.Get(ts.URL + "/api/egress/allowlist")
	if err != nil {
		t.Fatal(err)
	}
	var remaining []allowEntryJSON
	if err := json.NewDecoder(list.Body).Decode(&remaining); err != nil {
		t.Fatal(err)
	}
	list.Body.Close()
	if len(remaining) != 0 {
		t.Fatalf("%+v", remaining)
	}
}

func TestEgressAllowlistRejectsInvalidDomains(t *testing.T) {
	ts, srv := newTestServer(t, &fakeLLM{})
	client := loginClient(t, ts)
	cases := []struct {
		name   string
		domain string
	}{
		{"scheme", "http://x.com"},
		{"port", "x.com:443"},
		{"path", "x.com/path"},
		{"bare-tld", "*.com"},
		{"empty-label", "a..b.com"},
		{"mid-wildcard", "*.x.*.com"},
		{"ip-literal", "127.0.0.1"},
		{"empty", ""},
		{"label-too-long", strings.Repeat("a", 64) + ".com"},
		{"total-too-long", strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 63) + ".com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := postDomain(t, client, ts, tc.domain)
			resp.Body.Close()
			if resp.StatusCode != http.StatusBadRequest {
				t.Fatalf("status %d", resp.StatusCode)
			}
		})
	}
	entries, err := srv.Store.AllowEntries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("%+v", entries)
	}
}

func TestEgressAllowlistAcceptsMaxLabelLength(t *testing.T) {
	ts, _ := newTestServer(t, &fakeLLM{})
	client := loginClient(t, ts)
	domain := strings.Repeat("a", 63) + ".com"
	resp := postDomain(t, client, ts, domain)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestEgressAllowlistReaddUpdatesAddedBy(t *testing.T) {
	ts, srv := newTestServer(t, &fakeLLM{})
	if err := srv.Store.AddDomain(context.Background(), "example.com", "system"); err != nil {
		t.Fatal(err)
	}
	client := loginClient(t, ts)
	resp := postDomain(t, client, ts, "example.com")
	var added allowEntryJSON
	if err := json.NewDecoder(resp.Body).Decode(&added); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || added.AddedBy != "you" {
		t.Fatalf("%d %+v", resp.StatusCode, added)
	}
	list, err := client.Get(ts.URL + "/api/egress/allowlist")
	if err != nil {
		t.Fatal(err)
	}
	var entries []allowEntryJSON
	if err := json.NewDecoder(list.Body).Decode(&entries); err != nil {
		t.Fatal(err)
	}
	list.Body.Close()
	if len(entries) != 1 || entries[0] != (allowEntryJSON{"example.com", "you"}) {
		t.Fatalf("%+v", entries)
	}
}

func TestEgressAllowlistWithNilAllow(t *testing.T) {
	ts, srv := newTestServerWith(t, &fakeLLM{}, func(s *Server) { s.Allow = nil })
	client := loginClient(t, ts)
	resp := postDomain(t, client, ts, "example.com")
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("post status %d", resp.StatusCode)
	}
	entries, err := srv.Store.AllowEntries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Domain != "example.com" {
		t.Fatalf("%+v", entries)
	}
	req, err := http.NewRequest(http.MethodDelete, ts.URL+"/api/egress/allowlist/example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	del, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	del.Body.Close()
	if del.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status %d", del.StatusCode)
	}
	entries, err = srv.Store.AllowEntries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("%+v", entries)
	}
}

func TestEgressAuditAPI(t *testing.T) {
	ts, srv := newTestServer(t, &fakeLLM{})
	client := loginClient(t, ts)
	for i := 0; i < 3; i++ {
		source := []string{"workspace", "workspace", "browser"}[i]
		if err := srv.Store.LogEgress(context.Background(), source, []string{"a.com", "b.com", "c.com"}[i], "GET", i == 2); err != nil {
			t.Fatal(err)
		}
	}
	resp, err := client.Get(ts.URL + "/api/egress/audit?limit=2")
	if err != nil {
		t.Fatal(err)
	}
	var entries []auditEntryJSON
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(entries) != 2 || entries[0].Domain != "c.com" || !entries[0].Allowed || entries[0].Source != "browser" || entries[1].Domain != "b.com" || entries[1].Source != "workspace" {
		t.Fatalf("%d %+v", resp.StatusCode, entries)
	}

	bad, err := client.Get(ts.URL + "/api/egress/audit?limit=abc")
	if err != nil {
		t.Fatal(err)
	}
	bad.Body.Close()
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d", bad.StatusCode)
	}
}

func TestHubPublishesToWebSocket(t *testing.T) {
	ts, srv := newTestServer(t, &fakeLLM{})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	for i := 0; i < 200; i++ {
		srv.Hub.mu.Lock()
		n := len(srv.Hub.subs)
		srv.Hub.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	srv.Hub.Publish(agent.Event{Type: "egress_blocked", Text: "evil.example"})
	var e agent.Event
	if err := wsjson.Read(ctx, conn, &e); err != nil {
		t.Fatal(err)
	}
	if e.Type != "egress_blocked" || e.Text != "evil.example" {
		t.Fatalf("%+v", e)
	}
}

func TestHubPublishDoesNotBlockOnSlowSubscriber(t *testing.T) {
	hub := NewHub()
	_, unsubscribe := hub.Subscribe()
	defer unsubscribe()
	done := make(chan struct{})
	go func() {
		for i := 0; i < 100; i++ {
			hub.Publish(agent.Event{Type: "egress_blocked", Text: "evil.example"})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Publish blocked on slow subscriber")
	}
}

func waitHubSubscribers(t *testing.T, hub *Hub, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		hub.mu.Lock()
		n := len(hub.subs)
		hub.mu.Unlock()
		if n == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("hub subscribers = %d, want %d", n, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestHubUnsubscribesOnWebSocketDisconnect(t *testing.T) {
	ts, srv := newTestServer(t, &fakeLLM{})
	baseline := runtime.NumGoroutine()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	waitHubSubscribers(t, srv.Hub, 1)
	conn.CloseNow()
	waitHubSubscribers(t, srv.Hub, 0)
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > baseline {
		if time.Now().After(deadline) {
			t.Fatalf("goroutine leak: baseline %d now %d", baseline, runtime.NumGoroutine())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWebSocketWorksWithNilHub(t *testing.T) {
	ts, _ := newTestServerWith(t, &fakeLLM{}, func(s *Server) { s.Hub = nil })
	client := loginClient(t, ts)
	id := createSession(t, client, ts)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/ws", &websocket.DialOptions{HTTPHeader: authHeader()})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, clientMessage{Type: "prompt_send", SessionID: id, Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}
	for {
		var e agent.Event
		if err := wsjson.Read(ctx, conn, &e); err != nil {
			t.Fatal(err)
		}
		if e.Type == "turn_done" {
			break
		}
	}
}
