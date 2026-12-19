package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func sshKeys(t *testing.T) (priv, pub string) {
	t.Helper()
	p, k, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(k, "")
	if err != nil {
		t.Fatal(err)
	}
	sp, _ := ssh.NewPublicKey(p)
	return string(pem.EncodeToMemory(block)), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sp)))
}

func TestSSHHostsAPI(t *testing.T) {
	ts, srv := newTestServerWith(t, nil, nil)
	client := loginClient(t, ts)
	priv, pub := sshKeys(t)
	put := func(hosts any) (int, []byte) {
		b, _ := json.Marshal(map[string]any{"hosts": hosts})
		return doJSON(t, client, http.MethodPut, ts.URL+"/api/ssh/hosts", string(b))
	}
	host := map[string]any{"name": "web1", "host": "10.0.0.5", "user": "deploy", "private_key": priv, "host_key": pub}

	status, body := put([]any{host})
	if status != http.StatusOK {
		t.Fatalf("put status=%d body=%s", status, body)
	}
	if strings.Contains(string(body), "PRIVATE KEY") {
		t.Fatalf("PUT leaked the private key: %s", body)
	}
	if got := srv.Config.Load().SSHHosts; len(got) != 1 || got[0].PrivateKey != priv {
		t.Fatalf("key not stored: %+v", got)
	}
	status, body = doJSON(t, client, http.MethodGet, ts.URL+"/api/ssh/hosts", "")
	if status != http.StatusOK || strings.Contains(string(body), "PRIVATE KEY") || !strings.Contains(string(body), `"has_key":true`) || !strings.Contains(string(body), "SHA256:") {
		t.Fatalf("list status=%d body=%s", status, body)
	}

	// Saving again without a key keeps the stored one; approval can change.
	edit := map[string]any{"name": "web1", "host": "10.0.0.5", "user": "deploy", "host_key": pub, "approval": "auto"}
	if status, body = put([]any{edit}); status != http.StatusOK {
		t.Fatalf("edit status=%d body=%s", status, body)
	}
	if got := srv.Config.Load().SSHHosts[0]; got.PrivateKey != priv || got.Approval != "auto" {
		t.Fatalf("edit lost key or approval: %+v", got)
	}

	bad := []map[string]any{
		{"name": "Bad Name", "host": "h", "user": "u", "private_key": priv, "host_key": pub},
		{"name": "new", "host": "h", "user": "u", "host_key": pub},
		{"name": "x", "host": "h", "user": "u", "private_key": "junk", "host_key": pub},
		{"name": "x", "host": "h", "user": "u", "private_key": priv, "host_key": "junk"},
		{"name": "x", "host": "h", "user": "u", "private_key": priv, "host_key": pub, "approval": "smart"},
	}
	for i, b := range bad {
		if status, body := put([]any{b}); status != http.StatusBadRequest {
			t.Errorf("case %d: status=%d body=%s", i, status, body)
		}
	}
	if status, _ := put([]any{host, host}); status != http.StatusBadRequest {
		t.Error("duplicate names accepted")
	}

	if status, body = put([]any{}); status != http.StatusOK || len(srv.Config.Load().SSHHosts) != 0 {
		t.Fatalf("clear status=%d body=%s", status, body)
	}
	if status, _ := doJSON(t, client, http.MethodPost, ts.URL+"/api/ssh/scan", `{"host":""}`); status != http.StatusBadRequest {
		t.Errorf("scan with no host: status=%d", status)
	}
}

func TestSSHHostsRequireLogin(t *testing.T) {
	ts, _ := newTestServerWith(t, nil, nil)
	for _, path := range []string{"/api/ssh/hosts", "/api/ssh/scan"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusMethodNotAllowed {
			t.Errorf("%s: unauthenticated status=%d", path, resp.StatusCode)
		}
	}
}
