package main

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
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
	"github.com/aaronburt/j3/internal/execclient"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/proxy"
	"github.com/aaronburt/j3/internal/server"
	"github.com/aaronburt/j3/internal/store"
)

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

func internalGuard(blocked []netip.Prefix, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ap, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
			ip := ap.Addr().Unmap()
			for _, p := range blocked {
				if p.Contains(ip) {
					http.Error(w, "forbidden", http.StatusForbidden)
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func main() {
	blocked, err := parseCIDRs(env("JAMMY_INTERNAL_CIDR", "172.30.0.0/24"))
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
	go func() {
		for e := range audit {
			db.LogEgress(context.Background(), e.Host, e.Method, e.Allowed)
		}
	}()

	runtime := config.NewHolder(config.SeedRuntime())
	llmClient, err := llm.New(ctx, runtime)
	if err != nil {
		log.Fatal(err)
	}
	defer llmClient.Close()
	srv := &server.Server{
		Store:       db,
		Config:      runtime,
		Agent:       &agent.Agent{Store: db, LLM: llmClient, Workspace: exec, Config: runtime},
		AccessToken: cfgEnv.AccessToken,
		SessionKey:  sessionKey(cfgEnv.MasterKey, cfgEnv.AccessToken),
	}
	egress := &http.Server{
		Addr: env("JAMMY_PROXY_ADDR", "172.30.0.2:3128"),
		Handler: &proxy.Proxy{
			Allowlist: allow,
			Audit: func(e proxy.Event) {
				select {
				case audit <- e:
				default:
				}
			},
		},
		ReadHeaderTimeout: 30 * time.Second,
	}

	mux := http.NewServeMux()
	mux.Handle("/", srv.Handler())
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
	api := &http.Server{
		Addr:              env("JAMMY_LISTEN_ADDR", ":8080"),
		Handler:           internalGuard(blocked, mux),
		ReadHeaderTimeout: 30 * time.Second,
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

	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	egress.Shutdown(shutdown)
	api.Shutdown(shutdown)
}
