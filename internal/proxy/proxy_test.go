package proxy

import (
	"bufio"
	"context"
	"encoding/binary"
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
		"100.64.0.1":             true,
		"100.127.255.254":        true,
		"100.63.255.255":         false,
		"100.128.0.0":            false,
		"172.16.0.1":             true,
		"172.30.0.2":             true,
		"172.31.0.2":             true,
		"192.168.1.1":            true,
		"169.254.169.254":        true,
		"0.0.0.0":                true,
		"0.1.2.3":                true,
		"0.255.255.255":          true,
		"1.0.0.0":                false,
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
		"::ffff:100.64.0.1":      true,
		"::ffff:0.1.2.3":         true,
		"8.8.8.8":                false,
		"1.1.1.1":                false,
		"2606:4700:4700::1111":   false,
		"::ffff:8.8.8.8":         false,
		"192.0.0.1":              true,
		"192.0.2.1":              true,
		"198.18.0.1":             true,
		"198.51.100.1":           true,
		"203.0.113.1":            true,
		"240.0.0.1":              true,
		"255.255.255.255":        true,
		"100::1":                 true,
		"2001:db8::1":            true,
		"2002:c000:0201::1":      true,
		"64:ff9b::8.8.8.8":       true,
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
	if len(audit.events) != 2 || !audit.events[0].Allowed || audit.events[1].Allowed || audit.events[1].Host != "blocked.test" || audit.events[0].Source != "workspace" || audit.events[1].Source != "workspace" {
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

func TestBlockedTargetsBothListeners(t *testing.T) {
	targets := []string{
		"127.0.0.1:80",
		"[::1]:80",
		"10.0.0.5:80",
		"100.64.0.1:80",
		"100.127.255.254:80",
		"172.30.0.2:8080",
		"172.31.0.2:8080",
		"169.254.169.254:80",
		"[::ffff:127.0.0.1]:80",
		"[::ffff:a9fe:a9fe]:80",
		"0.0.0.0:80",
		"0.1.2.3:80",
		"localhost:80",
	}
	hosts := make([]string, len(targets))
	for i, target := range targets {
		hosts[i] = hostOnly(target)
	}
	listeners := map[string]func(t *testing.T) string{
		"workspace": func(t *testing.T) string {
			return startProxy(t, &Proxy{Allowlist: NewAllowlist(hosts...)})
		},
		"browser": func(t *testing.T) string {
			return startProxy(t, &Proxy{AllowAll: true, Source: "browser"})
		},
	}
	for name, start := range listeners {
		t.Run(name, func(t *testing.T) {
			proxyAddr := start(t)
			pu, _ := url.Parse("http://" + proxyAddr)
			client := &http.Client{
				Transport: &http.Transport{Proxy: http.ProxyURL(pu)},
				Timeout:   10 * time.Second,
			}
			for _, target := range targets {
				status, c, _ := connectStatus(t, proxyAddr, target)
				c.Close()
				if status != http.StatusForbidden {
					t.Errorf("CONNECT %s: %d", target, status)
				}
				resp, err := client.Get("http://" + target + "/")
				if err != nil {
					t.Errorf("GET %s: %v", target, err)
					continue
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusForbidden {
					t.Errorf("GET %s: %d", target, resp.StatusCode)
				}
			}
		})
	}
}

func TestBrowserListenerAllowsPublicHost(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok " + r.Host))
	}))
	defer origin.Close()
	browserAudit := &auditLog{}
	browserAddr := startProxy(t, &Proxy{
		AllowAll:    true,
		Source:      "browser",
		Audit:       browserAudit.add,
		DialContext: redirectTo(origin.Listener.Addr().String()),
	})
	pu, _ := url.Parse("http://" + browserAddr)
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}, Timeout: 10 * time.Second}
	resp, err := client.Get("http://public.example/x")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("browser GET: %d", resp.StatusCode)
	}
	status, c, _ := connectStatus(t, browserAddr, "public.example:443")
	c.Close()
	if status != http.StatusOK {
		t.Fatalf("browser CONNECT: %d", status)
	}
	browserAudit.mu.Lock()
	browserEvents := append([]Event(nil), browserAudit.events...)
	browserAudit.mu.Unlock()
	if len(browserEvents) != 2 || !browserEvents[0].Allowed || !browserEvents[1].Allowed ||
		browserEvents[0].Source != "browser" || browserEvents[1].Source != "browser" || browserEvents[1].Host != "public.example" {
		t.Fatalf("browser audit: %+v", browserEvents)
	}

	workspaceAudit := &auditLog{}
	workspaceAddr := startProxy(t, &Proxy{
		Allowlist:   NewAllowlist("allowed.example"),
		Audit:       workspaceAudit.add,
		DialContext: redirectTo(origin.Listener.Addr().String()),
	})
	pu, _ = url.Parse("http://" + workspaceAddr)
	client = &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}, Timeout: 10 * time.Second}
	resp, err = client.Get("http://allowed.example/x")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("workspace allowed GET: %d", resp.StatusCode)
	}
	resp, err = client.Get("http://public.example/x")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("workspace blocked GET: %d", resp.StatusCode)
	}
	status, c, _ = connectStatus(t, workspaceAddr, "public.example:443")
	c.Close()
	if status != http.StatusForbidden {
		t.Fatalf("workspace blocked CONNECT: %d", status)
	}
	status, c, _ = connectStatus(t, workspaceAddr, "allowed.example:443")
	c.Close()
	if status != http.StatusOK {
		t.Fatalf("workspace allowed CONNECT: %d", status)
	}
	workspaceAudit.mu.Lock()
	workspaceEvents := append([]Event(nil), workspaceAudit.events...)
	workspaceAudit.mu.Unlock()
	if len(workspaceEvents) != 4 || !workspaceEvents[0].Allowed || workspaceEvents[1].Allowed || workspaceEvents[2].Allowed || !workspaceEvents[3].Allowed {
		t.Fatalf("workspace audit: %+v", workspaceEvents)
	}
	for _, e := range workspaceEvents {
		if e.Source != "workspace" {
			t.Fatalf("workspace audit source: %+v", e)
		}
	}
}

func fakeResolver(t *testing.T, ip net.IP) *net.Resolver {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if resp, ok := dnsReply(buf[:n], ip.To4()); ok {
				pc.WriteTo(resp, addr)
			}
		}
	}()
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "udp", pc.LocalAddr().String())
		},
	}
}

func dnsReply(query []byte, ip net.IP) ([]byte, bool) {
	if len(query) < 12 {
		return nil, false
	}
	off := 12
	for off < len(query) {
		l := int(query[off])
		off++
		if l == 0 {
			break
		}
		if off+l > len(query) {
			return nil, false
		}
		off += l
	}
	if off+4 > len(query) {
		return nil, false
	}
	qtype := binary.BigEndian.Uint16(query[off : off+2])
	qend := off + 4
	answer := uint16(0)
	if qtype == 1 && ip != nil {
		answer = 1
	}
	resp := make([]byte, 0, qend+16)
	resp = append(resp, query[0], query[1], 0x81, 0x80, 0, 1, 0, byte(answer), 0, 0, 0, 0)
	resp = append(resp, query[12:qend]...)
	if answer == 1 {
		resp = append(resp, 0xc0, 0x0c, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4)
		resp = append(resp, ip...)
	}
	return resp, true
}

func TestBlockedDialAuditedDenied(t *testing.T) {
	resolver := fakeResolver(t, net.IPv4(127, 0, 0, 1))
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		return safeDialContext(ctx, network, address, resolver)
	}
	listeners := map[string]func(*auditLog) *Proxy{
		"workspace": func(audit *auditLog) *Proxy {
			return &Proxy{
				Allowlist:   NewAllowlist("127.0.0.1", "rebind.test"),
				Audit:       audit.add,
				DialContext: dial,
			}
		},
		"browser": func(audit *auditLog) *Proxy {
			return &Proxy{
				AllowAll:    true,
				Source:      "browser",
				Audit:       audit.add,
				DialContext: dial,
			}
		},
	}
	for name, makeProxy := range listeners {
		t.Run(name, func(t *testing.T) {
			audit := &auditLog{}
			proxyAddr := startProxy(t, makeProxy(audit))
			pu, _ := url.Parse("http://" + proxyAddr)
			client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}, Timeout: 10 * time.Second}
			source := name
			var want []Event
			for _, target := range []string{"127.0.0.1:80", "rebind.test:80"} {
				status, c, _ := connectStatus(t, proxyAddr, target)
				c.Close()
				if status != http.StatusForbidden {
					t.Fatalf("CONNECT %s: %d", target, status)
				}
				want = append(want, Event{Host: hostOnly(target), Method: http.MethodConnect, Allowed: false, Source: source})
				resp, err := client.Get("http://" + target + "/")
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != http.StatusForbidden {
					t.Fatalf("GET %s: %d", target, resp.StatusCode)
				}
				want = append(want, Event{Host: hostOnly(target), Method: http.MethodGet, Allowed: false, Source: source})
			}
			audit.mu.Lock()
			events := append([]Event(nil), audit.events...)
			audit.mu.Unlock()
			if len(events) != len(want) {
				t.Fatalf("audit: got %+v want %+v", events, want)
			}
			for i := range want {
				if events[i] != want[i] {
					t.Fatalf("audit %d: got %+v want %+v", i, events[i], want[i])
				}
			}
		})
	}
}

func TestRedirectToPrivateBlocked(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer origin.Close()
	resolver := fakeResolver(t, net.IPv4(127, 0, 0, 1))
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(address)
		if err == nil && strings.EqualFold(host, "public.example") {
			var d net.Dialer
			return d.DialContext(ctx, network, origin.Listener.Addr().String())
		}
		return safeDialContext(ctx, network, address, resolver)
	}
	for name, p := range map[string]*Proxy{
		"workspace": {Allowlist: NewAllowlist("public.example"), DialContext: dial},
		"browser":   {AllowAll: true, Source: "browser", DialContext: dial},
	} {
		t.Run(name, func(t *testing.T) {
			proxyAddr := startProxy(t, p)
			pu, _ := url.Parse("http://" + proxyAddr)
			client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}, Timeout: 10 * time.Second}
			resp, err := client.Get("http://public.example/start")
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("redirect: %d", resp.StatusCode)
			}
		})
	}
}

func TestBlocksDNSRebinding(t *testing.T) {
	resolver := fakeResolver(t, net.IPv4(127, 0, 0, 1))
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		return safeDialContext(ctx, network, address, resolver)
	}
	for name, p := range map[string]*Proxy{
		"workspace": {Allowlist: NewAllowlist("rebind.test"), DialContext: dial},
		"browser":   {AllowAll: true, Source: "browser", DialContext: dial},
	} {
		t.Run(name, func(t *testing.T) {
			proxyAddr := startProxy(t, p)
			status, c, _ := connectStatus(t, proxyAddr, "rebind.test:80")
			c.Close()
			if status != http.StatusForbidden {
				t.Fatalf("CONNECT: %d", status)
			}
			pu, _ := url.Parse("http://" + proxyAddr)
			client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}, Timeout: 10 * time.Second}
			resp, err := client.Get("http://rebind.test/")
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden {
				t.Fatalf("GET: %d", resp.StatusCode)
			}
		})
	}
}

func TestNilAllowlistDeniesWithoutPanic(t *testing.T) {
	proxyAddr := startProxy(t, &Proxy{})
	status, c, _ := connectStatus(t, proxyAddr, "example.com:443")
	c.Close()
	if status != http.StatusForbidden {
		t.Fatalf("got %d want 403", status)
	}
}

func TestConnectPreservesPipelinedBytes(t *testing.T) {
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		c, err := echo.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		buf := make([]byte, 5)
		if _, err := c.Read(buf); err == nil {
			c.Write([]byte(strings.ToUpper(string(buf))))
		}
	}()
	proxyAddr := startProxy(t, &Proxy{
		Allowlist:   NewAllowlist("pypi.org"),
		DialContext: redirectTo(echo.Addr().String()),
	})
	c, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	c.Write([]byte("CONNECT pypi.org:443 HTTP/1.1\r\nHost: pypi.org:443\r\n\r\nhello"))
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	buf := make([]byte, 5)
	if _, err := br.Read(buf); err != nil || string(buf) != "HELLO" {
		t.Fatalf("pipelined tunnel got %q err=%v", buf, err)
	}
}
