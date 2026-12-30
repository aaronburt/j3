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
	"sync/atomic"
	"syscall"
	"time"

	"github.com/aaronburt/j3/internal/agent"
	"github.com/aaronburt/j3/internal/config"
	"github.com/aaronburt/j3/internal/cron"
	"github.com/aaronburt/j3/internal/execclient"
	"github.com/aaronburt/j3/internal/ipc"
	"github.com/aaronburt/j3/internal/llm"
	"github.com/aaronburt/j3/internal/proxy"
	"github.com/aaronburt/j3/internal/server"
	"github.com/aaronburt/j3/internal/sshgw"
	"github.com/aaronburt/j3/internal/store"
	"github.com/aaronburt/j3/internal/web"
)

const defaultInternalCIDR = "172.30.0.0/24,172.31.0.0/24,172.33.0.0/24"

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

func newProxyServer(addr string, p *proxy.Proxy) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           p,
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func healthHandler(health func(context.Context) (ipc.HealthResponse, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{"status": "ok"}
		status := http.StatusOK
		h, err := health(r.Context())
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
}

// egressAuditor writes proxy events to the store from one goroutine. When
// its buffer is full it drops events rather than slow the proxy, and logs
// how many it dropped.
type egressAuditor struct {
	events  chan proxy.Event
	done    chan struct{}
	dropped atomic.Int64
}

type egressLogger interface {
	LogEgress(ctx context.Context, source, host, method string, allowed bool) error
}

func newEgressAuditor(db egressLogger) *egressAuditor {
	a := &egressAuditor{events: make(chan proxy.Event, 256), done: make(chan struct{})}
	go func() {
		defer close(a.done)
		for e := range a.events {
			if n := a.dropped.Swap(0); n > 0 {
				log.Printf("egress audit: dropped %d events while the buffer was full", n)
			}
			if err := db.LogEgress(context.Background(), e.Source, e.Host, e.Method, e.Allowed); err != nil {
				log.Printf("egress audit: %v", err)
			}
		}
	}()
	return a
}

func (a *egressAuditor) record(e proxy.Event) {
	select {
	case a.events <- e:
	default:
		a.dropped.Add(1)
	}
}

// close stops accepting events and waits for queued ones to be written, or
// for ctx to end.
func (a *egressAuditor) close(ctx context.Context) {
	close(a.events)
	select {
	case <-a.done:
	case <-ctx.Done():
	}
	if n := a.dropped.Load(); n > 0 {
		log.Printf("egress audit: dropped %d events while the buffer was full", n)
	}
}

// resetLogin is `jammy-core reset-login`, for an owner who has lost their
// password or second factor. It needs the data directory, and so the host.
func resetLogin() error {
	dir := env("JAMMY_DATA_DIR", "/data")
	db, err := store.Open(filepath.Join(dir, "jammy.db"))
	if err != nil {
		return err
	}
	defer db.Close()
	return server.ResetLogin(context.Background(), db)
}

// backUpDaily copies the database once a day, checking hourly so that a day on
// which core was restarted or a copy failed is still covered.
func backUpDaily(ctx context.Context, db *store.Store, dataDir string) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		if err := db.DailyBackup(ctx, dataDir, time.Now()); err != nil && ctx.Err() == nil {
			log.Printf("database backup: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// restoreBackup is `jammy-core restore-backup [name]`, run while core is
// stopped. Without a name it lists the backups.
func restoreBackup(args []string) error {
	dir := env("JAMMY_DATA_DIR", "/data")
	if len(args) == 0 {
		names, err := store.Backups(dir)
		if err != nil {
			return err
		}
		if len(names) == 0 {
			fmt.Println("No backups yet.")
		}
		for _, n := range names {
			fmt.Println(n)
		}
		return nil
	}
	if err := store.Restore(dir, args[0]); err != nil {
		return err
	}
	fmt.Println("Restored. The database it replaced is kept as jammy.db.before-restore. Start jammy-core again.")
	return nil
}

// version is the release, such as "1.41", set at build time. A build from
// source has none.
var version = "dev"

// healthcheck asks the running core how it is. The updater runs it inside the
// container, which has no shell or curl.
func healthcheck(listen string) int {
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return ipc.HealthDown
	}
	client := &http.Client{Timeout: 10 * time.Second}
	res, err := client.Get("http://" + net.JoinHostPort("127.0.0.1", port) + "/api/health")
	if err != nil {
		return ipc.HealthDown
	}
	res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		return ipc.HealthOK
	case http.StatusServiceUnavailable:
		return ipc.HealthDegraded
	}
	return ipc.HealthDown
}

func main() {
	if len(os.Args) > 1 {
		if os.Args[1] == "healthcheck" {
			os.Exit(healthcheck(env("JAMMY_LISTEN_ADDR", ":8080")))
		}
		if os.Args[1] == "restore-backup" {
			if err := restoreBackup(os.Args[2:]); err != nil {
				log.Fatalf("restore-backup: %v", err)
			}
			return
		}
		if os.Args[1] != "reset-login" {
			log.Fatalf("unknown command %q", os.Args[1])
		}
		if err := resetLogin(); err != nil {
			log.Fatalf("reset-login: %v", err)
		}
		fmt.Println("Login reset. Restart jammy-core, then sign in with JAMMY_ACCESS_TOKEN.")
		return
	}
	blocked, err := parseCIDRs(env("JAMMY_INTERNAL_CIDR", defaultInternalCIDR))
	if err != nil {
		log.Fatalf("JAMMY_INTERNAL_CIDR: %v", err)
	}
	workspace := execclient.New(env("JAMMY_EXEC_SOCKET", "/run/jammy/execd.sock"))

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

	audit := newEgressAuditor(db)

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
	runtimeCfg := config.NewHolder(rc)
	llmClient, err := llm.New(ctx, runtimeCfg)
	if err != nil {
		log.Fatal(err)
	}
	defer llmClient.Close()
	brain := &agent.Brain{Dir: cfgEnv.DataDir}
	if err := brain.SeedSkills(); err != nil {
		log.Printf("default skills: %v", err)
	}
	ag := &agent.Agent{Store: db, LLM: llmClient, Workspace: workspace, Config: runtimeCfg, Brain: brain, Approvals: agent.NewApprovals()}
	if cfgEnv.SearxngURL != "" {
		ag.Search = &web.Searcher{BaseURL: cfgEnv.SearxngURL, HTTP: &http.Client{Timeout: 12 * time.Second}}
	}
	if cfgEnv.BrowserCDP != "" {
		ag.Fetch = &web.Fetcher{CDPURL: cfgEnv.BrowserCDP, Blocks: db}
		pages := &web.Browser{CDPURL: cfgEnv.BrowserCDP, Blocks: db}
		defer pages.Shutdown()
		ag.Browser = pages
	}
	if cfgEnv.SSHURL != "" {
		ag.SSH = sshgw.New(cfgEnv.SSHURL, cfgEnv.SSHSecret)
		log.Printf("ssh gateway enabled at %s", cfgEnv.SSHURL)
	}
	srv := &server.Server{
		Store:           db,
		Config:          runtimeCfg,
		Cipher:          cipher,
		Agent:           ag,
		Brain:           brain,
		Allow:           allow,
		Hub:             server.NewHub(),
		Origins:         parseOrigins(os.Getenv("JAMMY_ALLOWED_ORIGINS")),
		AccessToken:     cfgEnv.AccessToken,
		SessionKey:      sessionKey(cfgEnv.MasterKey, cfgEnv.AccessToken),
		WorkspaceHealth: workspace.Health,
		SearxngURL:      cfgEnv.SearxngURL,
		BrowserCDP:      cfgEnv.BrowserCDP,
		PTY:             workspace.DialPTY,
		SyncProviders:   llmClient.SyncProviders,
		Version:         version,
		Updater:         server.NewUpdater(env("JAMMY_UPDATER_SOCKET", "/run/jammy-update/updater.sock")),
	}
	auditHook := func(e proxy.Event) {
		audit.record(e)
		if !e.Allowed {
			srv.Hub.Publish(agent.Event{Type: "egress_blocked", Text: e.Host})
			srv.NoticeBlocked(e.Host)
		}
	}
	scheduler := cron.New(db, srv, runtimeCfg, srv.Hub.Publish)
	scheduler.Deliver = srv.DeliverScheduled
	// An app with a refresh script that may run unattended needs no model.
	scheduler.Script = func(ctx context.Context, job store.CronJob) bool {
		if !ag.RefreshByScript(ctx, job.ID) {
			return false
		}
		srv.Hub.Publish(agent.Event{Type: "apps_changed"})
		return true
	}
	srv.Cron = scheduler
	ag.Scheduler = scheduler
	goals := cron.NewGoals(db, srv, runtimeCfg, srv.Hub.Publish)
	goals.Deliver = srv.DeliverCheckin
	goals.Tidy = ag.TidyGoals
	srv.Goals = goals
	ag.WakeGoal = goals.Wake
	// Started once everything is wired: an overdue one-off job runs straight away.
	if err := scheduler.Start(ctx); err != nil {
		log.Fatal(err)
	}
	defer scheduler.Stop()
	goals.Start(ctx)
	defer goals.Stop()
	go backUpDaily(ctx, db, cfgEnv.DataDir)
	proxyAddr, err := validateProxyAddr("JAMMY_PROXY_ADDR", "172.30.0.2:3128")
	if err != nil {
		log.Fatal(err)
	}
	egress := newProxyServer(proxyAddr, &proxy.Proxy{
		Allowlist: allow,
		Source:    "workspace",
		Audit:     auditHook,
	})
	var browserEgress *http.Server
	if cfgEnv.BrowserCDP != "" {
		browserAddr, err := browserProxyAddr()
		if err != nil {
			log.Fatal(err)
		}
		browserEgress = newProxyServer(browserAddr, &proxy.Proxy{
			AllowAll: true,
			Source:   "browser",
			Audit:    auditHook,
		})
	}

	mux := http.NewServeMux()
	mux.Handle("GET /api/health", healthHandler(workspace.Health))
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
	audit.close(shutdown)
}
