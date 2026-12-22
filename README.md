# Jammy

Jammy is a self-hosted autonomous AI assistant. A single Go binary serves the
web UI, runs the agent loop, and routes LLM and MCP calls in process. The
agent's tools run in a separate, untrusted sandbox container with no direct
internet access.

[![CI](https://github.com/aaronburt/j3/actions/workflows/ci.yml/badge.svg)](https://github.com/aaronburt/j3/actions/workflows/ci.yml)

## Architecture

| Container | Role |
| --- | --- |
| `jammy-core` | Trusted control plane: web UI, agent loop, SQLite, LLM/MCP router, SSRF-hardened egress proxy. |
| `jammy-workspace` | Untrusted Ubuntu sandbox running `jammy-execd`. Internal network only; reaches the internet through core's allowlisting proxy. |
| `jammy-search` | Stock SearXNG for `web_search`. |
| `jammy-browser` | Headless Chromium for `web_fetch` and for clicking and filling in forms (`browser_*` tools), driven over CDP; egress only through core. |

See [PLAN.md](PLAN.md) for the full design and security model.

## Running

1. Copy `.env.example` to `.env` and fill it in:
   ```sh
   cp .env.example .env
   # 32-byte master key (encrypts provider API keys at rest)
   echo "JAMMY_MASTER_KEY=$(openssl rand -hex 32)" >> .env
   # login token for the web UI
   echo "JAMMY_ACCESS_TOKEN=$(openssl rand -base64 32)" >> .env
   echo "SEARXNG_SECRET=$(openssl rand -hex 32)" >> .env
   ```
   Add at least one provider key (`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`,
   `GEMINI_API_KEY` or `OPENCODE_API_KEY`), or add providers later in Settings.
   Delete the empty placeholder lines for any variable you appended.
2. Start the stack:
   ```sh
   docker compose up -d
   ```
   This pulls the prebuilt `jammy-core` and `jammy-workspace` images from
   GHCR (set `JAMMY_VERSION=1.2` to pin a release; default is `latest`). To
   build from your checkout instead, run `docker compose up -d --build`.
3. Open <http://127.0.0.1:8080> and log in with `JAMMY_ACCESS_TOKEN`.

The [Android app](android/README.md) is attached to each
[GitHub release](../../releases/latest).

The UI binds to `127.0.0.1` only. For remote access use a VPN (Tailscale,
WireGuard) or a TLS reverse proxy, and set `JAMMY_ALLOWED_ORIGINS` to the
origin you serve it from. Don't publish port 8080 on `0.0.0.0`: Docker
bypasses host firewalls such as UFW.

### SSH to trusted hosts (optional)

Jammy can run commands on machines you trust, through a separate `jammy-ssh`
container (the stock [gossh-mcp](https://github.com/aaronburt/gossh-mcp)
image). The container owns your SSH keys and pinned host keys; `jammy-core`
never sees them. It is off unless you turn it on:

1. Copy `gossh/gossh.example.json` to `gossh/gossh.json`. List your hosts, put
   each private key in `gossh/keys/`, and paste each server's host key
   (`ssh-keyscan -t ed25519 <host>`). Give each login a limited user.
2. Set a long random `secret` in `gossh.json` and the same value as
   `JAMMY_SSH_SECRET` in `.env`, plus `JAMMY_SSH_URL=http://jammy-ssh:8080/`
   and `COMPOSE_PROFILES=ssh`.
3. `docker compose up -d`. **Settings → Trusted SSH hosts** now lists your logins.

By default every `ssh_exec` goes through the smart classifier, which checks the
command against what you asked and prompts you when it strays. Per host you can
choose "Always ask me" or "Never ask". To turn SSH off, remove
`COMPOSE_PROFILES=ssh` and the two `JAMMY_SSH_*` lines and run
`docker compose up -d --remove-orphans`.

### Phone notifications (optional)

Install the [ntfy](https://ntfy.sh) app, subscribe to a long random topic, and
paste the topic address into **Settings > Notifications**. Jammy then tells you
when a scheduled job needs approval, has a report or fails. Anyone who knows a
public topic can read it, so the messages name only the job and tool.

### Saved goals

The **Goals** page keeps longer aims: each has a plan, a progress log, its own
chat and an optional check-in schedule. You can also ask in any chat, for
example "save this as a goal and check in weekly". A check-in does the next
piece of work, asks you when it is stuck, and waits for your approval like a
scheduled job does. Changing a goal's plan or schedule needs your approval.

### Time zone

Times you give ("every weekday at 8") are read in your browser's time zone, and
schedules keep that local hour when the clocks change. **Settings > Time zone**
overrides it. Schedules saved before this are unchanged and still run on the
server's clock (UTC); edit the hour to move one.

### Login security

- After 10 failed login or bearer-token attempts from one address within 5
  minutes, that address gets `429 Too Many Requests` until the window ends.
  Behind Docker's port mapping or a reverse proxy, every client can appear as
  the same address, so a lockout can also block you briefly. A long random
  `JAMMY_ACCESS_TOKEN` is still the real protection.
- **Settings → Log out everywhere** revokes every session cookie. The access
  token keeps working; change `JAMMY_ACCESS_TOKEN` and restart to revoke it.

## Development

Requires Go 1.27+ and Node 22+.

```sh
# Go
gofmt -l cmd internal
go vet ./...
go test -race ./...

# UI
cd ui
npm ci
npm run lint
npm test
npm run build   # type check + production build into dist/
npm run dev     # dev server
```

### Stack smoke test

`scripts/smoke-test.sh` checks the security gates from PLAN.md against a
running stack: API auth, workspace egress and SSRF blocking, network
isolation, exec cleanup and container hardening. CI runs it on every PR.

```sh
docker compose up -d --build
set -a; . ./.env; set +a
scripts/smoke-test.sh          # SKIP_NETWORK_CHECKS=1 to skip the pypi.org check
```

`internal/web/fetch_live_test.go` needs network access and only runs with
`go test -tags live ./internal/web`.
