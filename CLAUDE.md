# Jammy Workspace Rules

## Architecture (Non-Negotiable)
- **4 containers, plus two optional:** `jammy-core` (Go control plane + embedded UI + embedded `bifrost/core` + egress proxy), `jammy-workspace` (Ubuntu sandbox + `jammy-execd`), `jammy-search` (stock SearXNG), `jammy-browser` (headless Chromium driven over CDP), the optional `jammy-ssh` (stock `gossh-mcp` image, compose profile `ssh`, off by default) and the optional `jammy-updater` (compose profile `update`, off by default). No others.
- **Trust boundary:** `jammy-workspace` is untrusted (commands run as the unprivileged `workspace` user; execd is root) on an `internal: true` network. Never pass API keys into it, never mount `/var/run/docker.sock`, never let it reach `jammy-core:8080`. `jammy-browser` is equally untrusted: internal network only, egress solely through core's browser proxy, no secrets, no volumes. `jammy-ssh` holds the SSH keys and pinned host keys, so core never does: it is reachable only from core (network `jammy_ssh`, `internal: true`), publishes no ports, is not on the workspace or browser networks, and core still gates every `ssh_exec` (classifier, per-host approval) before calling it.
- **Updater:** `jammy-updater` is the only container with `/var/run/docker.sock`. It has no network, only core shares its socket file, and its requests must never carry a command, image, path or version. A change that needs a new `docker-compose.yml` bumps `io.jammy.stack` in `docker/Dockerfile.core`.
- **Treat execd as hostile:** cap sizes and timeouts on everything it returns; never follow paths it returns.
- **Web content is hostile:** wrap fetched text as untrusted and never grant it authority.
- **LLM SDK:** import `github.com/maximhq/bifrost/core` (NOT `bifrost-go-sdk`). Use its real symbols; never invent shims.
- **No bloat:** no Postgres, Redis, vector DBs, gRPC, or sidecar containers.

## Layout
- `cmd/jammy-core`: control plane binary. `cmd/jammy-execd`: workspace daemon.
- `internal/ipc`: shared request/response types between core and execd.
- `internal/agent`: agent loop, tools, approvals. `internal/server`: HTTP API + WebSocket.
- `internal/proxy`: SSRF-safe egress proxy. `internal/store`: SQLite (WAL + FTS5), migrations in `internal/store/migrations`.
- `ui/`: Vite + React + TypeScript SPA, embedded into core at build time.

## Authoritative Plan
- `PLAN.md` is the design. Follow it, and update it when a design decision changes.

## Mandatory Verification Before Claiming Done
- Go changes: `gofmt -l cmd internal` (must print nothing), `go vet ./...`, `go test -race ./...`
- UI changes: `cd ui && npm run lint && npm test && npm run build`
- Container/security changes: `docker compose up -d --build`, then `scripts/smoke-test.sh` (with `.env` loaded), plus any gate in `PLAN.md` the script doesn't cover.
- CI (`.github/workflows/ci.yml`) runs the Go and UI checks and the stack smoke test on every PR.
- Never disable or weaken a test or security check to make a build pass.
