package proxy

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBlockedAddr(t *testing.T) {
	cases := map[string]bool{
		"127.0.0.1":              true,
		"10.1.2.3":               true,
		"172.16.0.1":             true,
		"172.30.0.2":             true,
		"192.168.1.1":            true,
		"169.254.169.254":        true,
		"0.0.0.0":                true,
		"224.0.0.1":              true,
		"::1":                    true,
		"fc00::1":                true,
		"fd12:3456::1":           true,
		"fe80::1":                true,
		"::":                     true,
		"ff02::1":                true,
		"::ffff:127.0.0.1":       true,
		"::ffff:10.0.0.1":        true,
		"::ffff:169.254.169.254": true,
		"8.8.8.8":                false,
		"1.1.1.1":                false,
		"2606:4700:4700::1111":   false,
		"::ffff:8.8.8.8":         false,
	}
	for in, want := range cases {
		if got := blockedAddr(netip.MustParseAddr(in)); got != want {
			t.Errorf("%s: got %v want %v", in, got, want)
		}
	}
}

func TestSafeDialContextBlocksLoopback(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_, err = SafeDialContext(context.Background(), "tcp", ln.Addr().String())
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("got %v", err)
	}
	_, err = SafeDialContext(context.Background(), "tcp", "localhost:80")
	if !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("localhost: got %v", err)
	}
}

func TestAllowlist(t *testing.T) {
	a := NewAllowlist("pypi.org", "*.ubuntu.com")
	cases := map[string]bool{
		"pypi.org":                true,
		"PyPI.org":                true,
		"pypi.org.":               true,
		"evilpypi.org":            false,
		"sub.pypi.org":            false,
		"archive.ubuntu.com":      true,
		"a.b.ubuntu.com":          true,
		"ubuntu.com":              false,
		"notubuntu.com":           false,
		"ubuntu.com.evil.example": false,
		"example.com":             false,
	}
	for host, want := range cases {
		if got := a.Allowed(host); got != want {
			t.Errorf("%s: got %v want %v", host, got, want)
		}
	}
	a.Remove("pypi.org")
	if a.Allowed("pypi.org") {
		t.Error("remove failed")
	}
}

type auditLog struct {
	mu     sync.Mutex
	events []Event
}

func (l *auditLog) add(e Event) {
	l.mu.Lock()
	l.events = append(l.events, e)
	l.mu.Unlock()
}

func startProxy(t *testing.T, p *Proxy) string {
	t.Helper()
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func redirectTo(addr string) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
}

func TestForwardHTTP(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("hello " + r.Host))
	}))
	defer origin.Close()
	audit := &auditLog{}
	proxyAddr := startProxy(t, &Proxy{
		Allowlist:   NewAllowlist("mirror.test"),
		Audit:       audit.add,
		DialContext: redirectTo(origin.Listener.Addr().String()),
	})
	pu, _ := url.Parse("http://" + proxyAddr)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}}

	resp, err := client.Get("http://mirror.test/x")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("allowed: %d", resp.StatusCode)
	}

	resp, err = client.Get("http://blocked.test/x")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("blocked: %d", resp.StatusCode)
	}

	audit.mu.Lock()
	defer audit.mu.Unlock()
	if len(audit.events) != 2 || !audit.events[0].Allowed || audit.events[1].Allowed || audit.events[1].Host != "blocked.test" {
		t.Fatalf("audit: %+v", audit.events)
	}
}

func TestForwardRejectsRelativeAndPrivate(t *testing.T) {
	proxyAddr := startProxy(t, &Proxy{Allowlist: NewAllowlist("localhost", "127.0.0.1")})
	pu, _ := url.Parse("http://" + proxyAddr)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}}
	for _, target := range []string{"http://localhost:1/", "http://127.0.0.1:1/"} {
		resp, err := client.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 403 {
			t.Errorf("%s: %d", target, resp.StatusCode)
		}
	}
	resp, err := http.Get("http://" + proxyAddr + "/relative")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Errorf("relative: %d", resp.StatusCode)
	}
}

func connectStatus(t *testing.T, proxyAddr, target string) (int, net.Conn, *bufio.Reader) {
	t.Helper()
	c, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	c.Write([]byte("CONNECT " + target + " HTTP/1.1\r\nHost: " + target + "\r\n\r\n"))
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, c, br
}

func TestConnect(t *testing.T) {
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				b := make([]byte, 5)
				if _, err := c.Read(b); err == nil {
					c.Write([]byte(strings.ToUpper(string(b))))
				}
			}()
		}
	}()
	proxyAddr := startProxy(t, &Proxy{
		Allowlist:   NewAllowlist("pypi.org"),
		DialContext: redirectTo(echo.Addr().String()),
	})

	status, c, br := connectStatus(t, proxyAddr, "pypi.org:443")
	if status != 200 {
		t.Fatalf("allowed: %d", status)
	}
	c.Write([]byte("hello"))
	buf := make([]byte, 5)
	if _, err := br.Read(buf); err != nil || string(buf) != "HELLO" {
		t.Fatalf("tunnel: %q %v", buf, err)
	}
	c.Close()

	status, c, _ = connectStatus(t, proxyAddr, "example.com:443")
	c.Close()
	if status != 403 {
		t.Fatalf("blocked: %d", status)
	}
}

func TestConnectBlocksResolvedPrivateAddress(t *testing.T) {
	proxyAddr := startProxy(t, &Proxy{Allowlist: NewAllowlist("localhost", "169.254.169.254")})
	for _, target := range []string{"localhost:8080", "169.254.169.254:80"} {
		status, c, _ := connectStatus(t, proxyAddr, target)
		c.Close()
		if status != 403 {
			t.Errorf("%s: %d", target, status)
		}
	}
}
