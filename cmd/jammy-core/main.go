package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/cron"
	"github.com/aaronburt/j3/internal/execclient"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/proxy"
	"github.com/aaronburt/j3/internal/server"
	"github.com/aaronburt/j3/internal/store"
	"github.com/aaronburt/j3/internal/web"
)

const defaultInternalCIDR = "172.30.0.0/24,172.31.0.0/24"

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func parseCIDRs(list string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, s := range strings.Split(list, ",") {
		p, err := netip.ParsePrefix(strings.TrimSpace(s))
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func validateProxyAddr(envKey, fallback string) (string, error) {
	addr := env(envKey, fallback)
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("%s: %w", envKey, err)
	}
	if host == "" {
		return "", fmt.Errorf("%s: host must not be empty", envKey)
	}
	if ip, err := netip.ParseAddr(host); err == nil && ip.Unmap().IsUnspecified() {
		return "", fmt.Errorf("%s: host must not be unspecified: %s", envKey, host)
	}
	return addr, nil
}

func browserProxyAddr() (string, error) {
	return validateProxyAddr("JAMMY_BROWSER_PROXY_ADDR", "172.31.0.2:3129")
}

func parseOrigins(list string) []string {
	var out []string
	for _, s := range strings.Split(list, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func sessionKey(masterKey []byte, accessToken string) []byte {
	h := sha256.New()
	h.Write([]byte("jammy-session-v1:"))
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(len(masterKey)))
	h.Write(n[:])
	h.Write(masterKey)
	binary.BigEndian.PutUint64(n[:], uint64(len(accessToken)))
	h.Write(n[:])
	h.Write([]byte(accessToken))
	return h.Sum(nil)
}

func isPrefixGateway(ip netip.Addr, p netip.Prefix) bool {
	if !p.IsValid() || !p.Addr().Is4() || !ip.Is4() {
		return false
	}
	return p.Masked().Addr().Next() == ip
}

func internalGuard(blocked []netip.Prefix, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ap, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		ip := ap.Addr().Unmap()
		for _, p := range blocked {
			if p.Contains(ip) && !isPrefixGateway(ip, p) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func main() {
	blocked, err := parseCIDRs(env("JAMMY_INTERNAL_CIDR", defaultInternalCIDR))
	if err != nil {
		log.Fatalf("JAMMY_INTERNAL_CIDR: %v", err)
	}
	exec := execclient.New(env("JAMMY_EXEC_SOCKET", "/run/jammy/execd.sock"))

	cfgEnv, err := config.LoadEnv()
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	db, err := store.Open(filepath.Join(cfgEnv.DataDir, "jammy.db"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	if err := db.SeedAllowlist(ctx, proxy.StarterDomains); err != nil {
		log.Fatal(err)
	}
	domains, err := db.AllowedDomains(ctx)
	if err != nil {
		log.Fatal(err)
	}
	allow := proxy.NewAllowlist(domains...)

	audit := make(chan proxy.Event, 256)
	auditDone := make(chan struct{})
	go func() {
		defer close(auditDone)
		for e := range audit {
			if err := db.LogEgress(context.Background(), e.Source, e.Host, e.Method, e.Allowed); err != nil {
				log.Printf("egress audit: %v", err)
			}
		}
	}()

	cipher, err := config.NewCipher(cfgEnv.MasterKey)
	if err != nil {
		log.Fatal(err)
	}
	rc, err := config.Load(ctx, db, cipher)
	switch {
	case errors.Is(err, config.ErrNoRuntime) && errors.Is(err, store.ErrNotFound):
		rc, err = config.SeedRuntime()
		if err != nil {
			log.Fatal(err)
		}
	case err != nil:
		log.Fatal(err)
	}
	config.ApplyEnvKeys(rc)
	if err := config.ApplyEnvPrices(rc); err != nil {
		log.Fatal(err)
	}
	runtime := config.NewHolder(rc)
	llmClient, err := llm.New(ctx, runtime)
	if err != nil {
		log.Fatal(err)
	}
	defer llmClient.Close()
	brain := &agent.Brain{Dir: cfgEnv.DataDir}
	ag := &agent.Agent{Store: db, LLM: llmClient, Workspace: exec, Config: runtime, Brain: brain, Approvals: agent.NewApprovals()}
	if cfgEnv.SearxngURL != "" {
		ag.Search = &web.Searcher{BaseURL: cfgEnv.SearxngURL, HTTP: &http.Client{Timeout: 12 * time.Second}}
	}
	if cfgEnv.BrowserCDP != "" {
		ag.Fetch = &web.Fetcher{CDPURL: cfgEnv.BrowserCDP}
	}
	srv := &server.Server{
		Store:           db,
		Config:          runtime,
		Cipher:          cipher,
		Agent:           ag,
		Brain:           brain,
		Allow:           allow,
		Hub:             server.NewHub(),
		Origins:         parseOrigins(os.Getenv("JAMMY_ALLOWED_ORIGINS")),
		AccessToken:     cfgEnv.AccessToken,
		SessionKey:      sessionKey(cfgEnv.MasterKey, cfgEnv.AccessToken),
		WorkspaceHealth: exec.Health,
		SearxngURL:      cfgEnv.SearxngURL,
		BrowserCDP:      cfgEnv.BrowserCDP,
		PTY:             exec.DialPTY,
		SyncProviders:   llmClient.SyncProviders,
	}
	auditHook := func(e proxy.Event) {
		select {
		case audit <- e:
		default:
		}
		if !e.Allowed {
			srv.Hub.Publish(agent.Event{Type: "egress_blocked", Text: e.Host})
		}
	}
	scheduler := cron.New(db, srv.Agent, runtime, srv.Hub.Publish)
	srv.Cron = scheduler
	if err := scheduler.Start(ctx); err != nil {
		log.Fatal(err)
	}
	defer scheduler.Stop()
	proxyAddr, err := validateProxyAddr("JAMMY_PROXY_ADDR", "172.30.0.2:3128")
	if err != nil {
		log.Fatal(err)
	}
	egress := &http.Server{
		Addr: proxyAddr,
		Handler: &proxy.Proxy{
			Allowlist: allow,
			Source:    "workspace",
			Audit:     auditHook,
		},
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	var browserEgress *http.Server
	if cfgEnv.BrowserCDP != "" {
		browserAddr, err := browserProxyAddr()
		if err != nil {
			log.Fatal(err)
		}
		browserEgress = &http.Server{
			Addr: browserAddr,
			Handler: &proxy.Proxy{
				AllowAll: true,
				Source:   "browser",
				Audit:    auditHook,
			},
			ReadHeaderTimeout: 30 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{"status": "ok"}
		status := http.StatusOK
		h, err := exec.Health(r.Context())
		if err != nil {
			resp["status"] = "degraded"
			resp["workspace_error"] = err.Error()
			status = http.StatusServiceUnavailable
		} else {
			resp["workspace"] = h
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(resp)
	})
	handler := srv.Handler()
	mux.Handle("/api/", handler)
	mux.Handle("/ws", handler)
	mux.Handle("/", server.SPA())
	api := &http.Server{
		Addr:              env("JAMMY_LISTEN_ADDR", ":8080"),
		Handler:           internalGuard(blocked, mux),
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serve := func(name string, s *http.Server) {
		ln, err := net.Listen("tcp", s.Addr)
		if err != nil {
			log.Fatalf("%s: %v", name, err)
		}
		log.Printf("%s listening on %s", name, ln.Addr())
		if err := s.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("%s: %v", name, err)
		}
	}
	go serve("egress proxy", egress)
	go serve("api", api)
	if browserEgress != nil {
		go serve("browser proxy", browserEgress)
	}

	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	egress.Shutdown(shutdown)
	api.Shutdown(shutdown)
	if browserEgress != nil {
		browserEgress.Shutdown(shutdown)
	}
	close(audit)
	select {
	case <-auditDone:
	case <-shutdown.Done():
	}
}
