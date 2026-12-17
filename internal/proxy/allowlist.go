package proxy

import (
	"strings"
	"sync"
)

type Allowlist struct {
	mu       sync.RWMutex
	exact    map[string]struct{}
	suffixes map[string]struct{}
}

func NewAllowlist(domains ...string) *Allowlist {
	a := &Allowlist{exact: map[string]struct{}{}, suffixes: map[string]struct{}{}}
	for _, d := range domains {
		a.Add(d)
	}
	return a
}

func (a *Allowlist) Add(domain string) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	a.mu.Lock()
	defer a.mu.Unlock()
	if rest, ok := strings.CutPrefix(domain, "*."); ok {
		a.suffixes[rest] = struct{}{}
		return
	}
	a.exact[domain] = struct{}{}
}

func (a *Allowlist) Remove(domain string) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	a.mu.Lock()
	defer a.mu.Unlock()
	if rest, ok := strings.CutPrefix(domain, "*."); ok {
		delete(a.suffixes, rest)
		return
	}
	delete(a.exact, domain)
}

func (a *Allowlist) Allowed(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	a.mu.RLock()
	defer a.mu.RUnlock()
	if _, ok := a.exact[host]; ok {
		return true
	}
	for i := 0; i < len(host); i++ {
		if host[i] != '.' {
			continue
		}
		if _, ok := a.suffixes[host[i+1:]]; ok {
			return true
		}
	}
	return false
}

var StarterDomains = []string{
	"archive.ubuntu.com",
	"security.ubuntu.com",
	"deb.debian.org",
	"pypi.org",
	"files.pythonhosted.org",
	"registry.npmjs.org",
	"proxy.golang.org",
	"sum.golang.org",
	"crates.io",
	"raw.githubusercontent.com",
	"objects.githubusercontent.com",
}
