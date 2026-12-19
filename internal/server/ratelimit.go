package server

import (
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	loginMaxFailures = 10
	loginWindow      = 5 * time.Minute
	loginMaxClients  = 4096
)

// loginLimiter counts failed authentication attempts per client address in a
// fixed window. Once a client reaches loginMaxFailures it is refused until
// its window ends. It caps the speed of guessing the access token; with a
// strong random token, guessing is infeasible anyway.
type loginLimiter struct {
	mu      sync.Mutex
	now     func() time.Time
	clients map[string]*loginFailures
}

type loginFailures struct {
	count int
	reset time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{now: time.Now, clients: map[string]*loginFailures{}}
}

func clientKey(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// blocked reports whether key is locked out, and if so for how long.
func (l *loginLimiter) blocked(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.clients[key]
	if f == nil {
		return false, 0
	}
	now := l.now()
	if !now.Before(f.reset) {
		delete(l.clients, key)
		return false, 0
	}
	if f.count >= loginMaxFailures {
		return true, f.reset.Sub(now)
	}
	return false, 0
}

func (l *loginLimiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	f := l.clients[key]
	if f == nil || !now.Before(f.reset) {
		if len(l.clients) >= loginMaxClients {
			l.pruneLocked(now)
		}
		if len(l.clients) >= loginMaxClients {
			// Still full of live entries: refuse to grow. The new client is
			// simply not tracked, which errs towards availability.
			return
		}
		f = &loginFailures{reset: now.Add(loginWindow)}
		l.clients[key] = f
	}
	f.count++
}

func (l *loginLimiter) succeed(key string) {
	l.mu.Lock()
	delete(l.clients, key)
	l.mu.Unlock()
}

func (l *loginLimiter) pruneLocked(now time.Time) {
	for k, f := range l.clients {
		if !now.Before(f.reset) {
			delete(l.clients, k)
		}
	}
}
