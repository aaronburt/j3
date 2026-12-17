package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	cases := []string{
		"http://x.com",
		"x.com:443",
		"x.com/path",
		"*.com",
		"a..b.com",
		"*.x.*.com",
		"127.0.0.1",
		"",
	}
	for _, domain := range cases {
		t.Run(domain, func(t *testing.T) {
			resp := postDomain(t, client, ts, domain)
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
