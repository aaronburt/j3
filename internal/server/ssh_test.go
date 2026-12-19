package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/aaronburt/j3/internal/sshgw"
)

type stubGateway struct {
	logins []sshgw.Login
	err    error
}

func (g stubGateway) Logins(context.Context) ([]sshgw.Login, error)  { return g.logins, g.err }
func (g stubGateway) HasLogin(context.Context, string) (bool, error) { return true, g.err }
func (g stubGateway) Exec(context.Context, string, string, int) (sshgw.Result, error) {
	return sshgw.Result{}, errors.New("not used")
}

func TestSSHHostsDisabledWithoutGateway(t *testing.T) {
	ts, _ := newTestServerWith(t, nil, nil)
	client := loginClient(t, ts)
	status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/ssh/hosts", "")
	if status != http.StatusOK || !strings.Contains(string(body), `"enabled":false`) {
		t.Fatalf("status=%d body=%s", status, body)
	}
}

func TestSSHHostsAndApprovals(t *testing.T) {
	ts, srv := newTestServerWith(t, nil, nil)
	srv.Agent.SSH = stubGateway{logins: []sshgw.Login{{Name: "web1", Description: "Web"}, {Name: "db1"}}}
	client := loginClient(t, ts)

	status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/ssh/hosts", "")
	if status != http.StatusOK || !strings.Contains(string(body), `"enabled":true`) || !strings.Contains(string(body), `"web1"`) {
		t.Fatalf("list status=%d body=%s", status, body)
	}

	status, body = doJSON(t, client, http.MethodPut, ts.URL+"/api/ssh/approvals", `{"approvals":{"web1":"auto","db1":"ask","old":""}}`)
	if status != http.StatusOK {
		t.Fatalf("put status=%d body=%s", status, body)
	}
	got := srv.Config.Load().SSHApprovals
	if len(got) != 2 || got["web1"] != "auto" || got["db1"] != "ask" {
		t.Fatalf("stored approvals %v", got)
	}
	status, body = doJSON(t, client, http.MethodGet, ts.URL+"/api/ssh/hosts", "")
	if !strings.Contains(string(body), `"approval":"auto"`) {
		t.Fatalf("list lost approvals: %d %s", status, body)
	}

	for _, bad := range []string{`{}`, `{"approvals":{"web1":"smart"}}`, `{"approvals":{"":"ask"}}`, `nope`} {
		if status, _ := doJSON(t, client, http.MethodPut, ts.URL+"/api/ssh/approvals", bad); status != http.StatusBadRequest {
			t.Errorf("%s: status=%d", bad, status)
		}
	}
	if status, _ = doJSON(t, client, http.MethodPut, ts.URL+"/api/ssh/approvals", `{"approvals":{}}`); status != http.StatusOK || srv.Config.Load().SSHApprovals != nil {
		t.Fatalf("clear: status=%d approvals=%v", status, srv.Config.Load().SSHApprovals)
	}
}

func TestSSHHostsReportGatewayError(t *testing.T) {
	ts, srv := newTestServerWith(t, nil, nil)
	srv.Agent.SSH = stubGateway{err: errors.New("ssh gateway unreachable")}
	client := loginClient(t, ts)
	status, body := doJSON(t, client, http.MethodGet, ts.URL+"/api/ssh/hosts", "")
	if status != http.StatusOK || !strings.Contains(string(body), "unreachable") || !strings.Contains(string(body), `"enabled":true`) {
		t.Fatalf("status=%d body=%s", status, body)
	}
}

func TestSSHEndpointsRequireLogin(t *testing.T) {
	ts, _ := newTestServerWith(t, nil, nil)
	resp, err := http.Get(ts.URL + "/api/ssh/hosts")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("unauthenticated status=%d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/ssh/approvals", strings.NewReader(`{"approvals":{}}`))
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("unauthenticated put status=%d", resp.StatusCode)
	}
}
