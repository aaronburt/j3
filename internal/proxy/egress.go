package proxy

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"strings"
	"sync"
	"time"
)

const (
	idleTimeout   = 5 * time.Minute
	dialTimeout   = 20 * time.Second
	headerTimeout = 60 * time.Second
)

type Event struct {
	Host    string
	Method  string
	Allowed bool
	Source  string
}

type Proxy struct {
	Allowlist   *Allowlist
	AllowAll    bool
	Source      string
	Audit       func(Event)
	DialContext func(ctx context.Context, network, address string) (net.Conn, error)

	transport *http.Transport
	once      sync.Once
}

func (p *Proxy) dial() func(context.Context, string, string) (net.Conn, error) {
	if p.DialContext != nil {
		return p.DialContext
	}
	return SafeDialContext
}

func (p *Proxy) init() {
	p.once.Do(func() {
		p.transport = &http.Transport{
			DialContext:           p.dial(),
			ResponseHeaderTimeout: headerTimeout,
			IdleConnTimeout:       30 * time.Second,
			MaxIdleConns:          32,
		}
	})
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.init()
	if r.Method == http.MethodConnect {
		p.connect(w, r)
		return
	}
	p.forward(w, r)
}

func hostOnly(hostport string) string {
	h, _, err := net.SplitHostPort(hostport)
	if err != nil {
		h = hostport
	}
	return strings.ToLower(strings.Trim(h, "[]"))
}

func (p *Proxy) audit(host, method string, allowed bool) {
	if p.Audit == nil {
		return
	}
	source := p.Source
	if source == "" {
		source = "workspace"
	}
	p.Audit(Event{Host: host, Method: method, Allowed: allowed, Source: source})
}

func (p *Proxy) permit(w http.ResponseWriter, host, method string) bool {
	// Refuse blocked IP literals up front. The dialer would refuse them too,
	// but only once a socket exists: on a host without IPv6, [::1] fails
	// earlier with a 502 instead of the 403 every other blocked target gets.
	if addr, err := netip.ParseAddr(host); err == nil && blockedAddr(addr) {
		p.audit(host, method, false)
		http.Error(w, ErrBlockedAddress.Error()+": "+host, http.StatusForbidden)
		return false
	}
	if p.AllowAll || (p.Allowlist != nil && p.Allowlist.Allowed(host)) {
		return true
	}
	p.audit(host, method, false)
	http.Error(w, "domain not allowed: "+host, http.StatusForbidden)
	return false
}

type auditTransport struct {
	next http.RoundTripper
	done func(error)
}

func (t auditTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(req)
	t.done(err)
	return resp, err
}

func dialStatus(err error) int {
	if errors.Is(err, ErrBlockedAddress) {
		return http.StatusForbidden
	}
	return http.StatusBadGateway
}

func (p *Proxy) connect(w http.ResponseWriter, r *http.Request) {
	host := hostOnly(r.Host)
	if !p.permit(w, host, http.MethodConnect) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), dialTimeout)
	defer cancel()
	upstream, err := p.dial()(ctx, "tcp", r.Host)
	if err != nil {
		p.audit(host, http.MethodConnect, !errors.Is(err, ErrBlockedAddress))
		http.Error(w, err.Error(), dialStatus(err))
		return
	}
	p.audit(host, http.MethodConnect, true)
	hj, ok := w.(http.Hijacker)
	if !ok {
		upstream.Close()
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	client, brw, err := hj.Hijack()
	if err != nil {
		upstream.Close()
		return
	}
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		client.Close()
		upstream.Close()
		return
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if brw != nil && brw.Reader.Buffered() > 0 {
			buffered := make([]byte, brw.Reader.Buffered())
			if n, rerr := brw.Reader.Read(buffered); rerr == nil && n > 0 {
				upstream.SetWriteDeadline(time.Now().Add(idleTimeout))
				if _, werr := upstream.Write(buffered[:n]); werr != nil {
					closeWriteOrConn(upstream)
					return
				}
			}
		}
		pipe(upstream, client)
	}()
	go func() { defer wg.Done(); pipe(client, upstream) }()
	wg.Wait()
	client.Close()
	upstream.Close()
}

func closeWriteOrConn(dst net.Conn) {
	if cw, ok := dst.(interface{ CloseWrite() error }); ok {
		cw.CloseWrite()
	} else {
		dst.Close()
	}
}

func pipe(dst, src net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		src.SetReadDeadline(time.Now().Add(idleTimeout))
		n, err := src.Read(buf)
		if n > 0 {
			dst.SetWriteDeadline(time.Now().Add(idleTimeout))
			if _, werr := dst.Write(buf[:n]); werr != nil {
				break
			}
		}
		if err != nil {
			break
		}
	}
	closeWriteOrConn(dst)
}

func (p *Proxy) forward(w http.ResponseWriter, r *http.Request) {
	if !r.URL.IsAbs() || (r.URL.Scheme != "http") {
		http.Error(w, "proxy requests must be absolute http URLs", http.StatusBadRequest)
		return
	}
	host := hostOnly(r.URL.Host)
	if !p.permit(w, host, r.Method) {
		return
	}
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {},
		Transport: auditTransport{
			next: p.transport,
			done: func(err error) {
				p.audit(host, r.Method, !errors.Is(err, ErrBlockedAddress))
			},
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			http.Error(w, err.Error(), dialStatus(err))
		},
	}
	rp.ServeHTTP(w, r)
}
