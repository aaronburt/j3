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

Two more are optional and off by default: `jammy-ssh` ([SSH to trusted
hosts](#ssh-to-trusted-hosts-optional)) and `jammy-updater` ([updating from
Jammy](#updating-from-jammy-optional)).

See [PLAN.md](PLAN.md) for the full design and security model.

## Running

You need Docker Engine 28 or newer with Docker Compose.

1. Copy `.env.example` to `.env` and fill it in:
   ```sh
   cp .env.example .env
   # 32-byte master key (encrypts provider API keys at rest)
   echo "JAMMY_MASTER_KEY=$(openssl rand -hex 32)" >> .env
   # first sign-in key; once you set a username and password it is an API key
   echo "JAMMY_ACCESS_TOKEN=$(openssl rand -base64 32)" >> .env
   echo "SEARXNG_SECRET=$(openssl rand -hex 32)" >> .env
   ```
   Add at least one provider key (`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`,
   `GEMINI_API_KEY` or `OPENCODE_API_KEY`), or add providers later in Settings.
   Delete the empty placeholder lines for any variable you appended.

   For Claude, use an API key from <https://platform.claude.com> with the
   provider name `anthropic`. Its models, reasoning levels and prices then
   appear on their own.
2. Start the stack:
   ```sh
   docker compose up -d
   ```
   This pulls the prebuilt `jammy-core` and `jammy-workspace` images from
   GHCR (set `JAMMY_VERSION=1.2` to pin a release; default is `latest`). To
   build from your checkout instead, run `docker compose up -d --build`.
3. Open <http://127.0.0.1:8080>, log in with `JAMMY_ACCESS_TOKEN`, and choose a
   username and password.

Jammy's commands run in its sandbox as an ordinary user. It can write in
`/workspace`, which is kept, and in its home folder and `/tmp`, which are not.
It asks you before installing any system package. A `.jammy-bootstrap.sh` in
`/workspace` also runs without root, so it can no longer run `apt`.

To update by hand, run `docker compose pull && docker compose up -d` here
(`git pull` first, for releases that change `docker-compose.yml`). If Compose
says a network needs to be recreated, or an old network is still in use, run
`docker compose down` and then `docker compose up -d`. Your data is kept.

The containers start again after a crash or a server reboot, as long as Docker
itself starts at boot (`sudo systemctl enable docker`). One you stop by hand
stays stopped until you run `docker compose up -d`.

The [Android app](android/README.md) is attached to each
[GitHub release](../../releases/latest).

The UI binds to `127.0.0.1` only. For remote access use a VPN (Tailscale,
WireGuard) or a TLS reverse proxy, and set `JAMMY_ALLOWED_ORIGINS` to the
origin you serve it from. Don't publish port 8080 on `0.0.0.0`: Docker
bypasses host firewalls such as UFW.

### Updating from Jammy (optional)

A small `jammy-updater` container can update Jammy for you, so you don't need to
sign in to the server. Turn it on once:

1. `git pull`, so that `docker-compose.yml` has the updater.
2. Add `COMPOSE_PROFILES=update` to `.env` (`ssh,update` if SSH is on).
3. `docker compose pull && docker compose up -d`

**Settings > General > Updates** then shows when there is a newer release and
has the button that installs it (the API is in [docs/API.md](docs/API.md)). The updater stops
Jammy, copies its data, starts the new images and waits for them to answer. If
they don't, it puts the old images and the copied data back. Jammy is away for
a few seconds, or a couple of minutes if it has to go back. As with any update,
programs installed in the sandbox outside `/workspace` are reset.

Know what you are turning on: the updater has the Docker socket, which is
control of this server. It has no network and publishes nothing. Only
`jammy-core` can reach it, through a socket file, and all it accepts is "update"
and "how did it go". The agent and its sandbox cannot reach it.

It will refuse, and say why, when:

- a release also changes `docker-compose.yml`;
- `JAMMY_VERSION` pins a release, or you run a build from source;
- the running containers no longer match `.env` and `docker-compose.yml`. Keep
  every setting in `.env`, not in your shell.

It updates `jammy-core` and `jammy-workspace` only, never itself; a manual
`docker compose pull` updates it.

### Database backups

Jammy copies its database once a day and keeps the last seven copies in
`/data/backups`. They cover a damaged database or something deleted by mistake,
not the loss of the server or its disk. To go back to one:

```sh
docker compose stop jammy-core
docker compose run --rm --no-deps jammy-core restore-backup                      # list them
docker compose run --rm --no-deps jammy-core restore-backup jammy-2026-12-29.db  # restore one
docker compose start jammy-core
```

Anything done since that day is lost from Jammy's data. The database it replaced
is kept as `/data/jammy.db.before-restore`. Memory and skill files are not part
of these backups.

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
example "save this as a goal and check in weekly". Work starts straight away, and
carries on as soon as you answer a question, with or without a schedule. A
check-in does every step it can, ticks one off only with proof, and ends by
saying what comes next: carry on, a question for you, waiting for something else,
or done. Before it stops, a second look at the result sends it back to work if it
gave up too early. It waits for your approval like a scheduled job
does. Changing a goal's plan or schedule needs your approval.

Between check-ins a heartbeat (every 15 minutes; set in Settings, 0 for off)
looks for goals that can go on now. It reads only the database, and calls the
model only when it finds one. `HEARTBEAT.md`, under Settings > Memory, holds
the rules Jammy follows when it plans a goal, works on one or asks you something.
Goals use the highest reasoning level your model offers, unless you choose
another in Settings.

### Time zone

Times you give ("every weekday at 8") are read in your browser's time zone, and
schedules keep that local hour when the clocks change. **Settings > Time zone**
overrides it. Schedules saved before this are unchanged and still run on the
server's clock (UTC); edit the hour to move one.

### Signing in

After the first sign-in with `JAMMY_ACCESS_TOKEN` you pick a username and
password (12 characters or more). From then on the token no longer signs in; it
carries on as an API key that you can rotate or revoke. **Settings** also has:

- **Authenticator codes** (TOTP), with ten one-time recovery codes.
- **Passkeys**, to sign in with a fingerprint, face or security key. They need
  Jammy opened on a domain name over HTTPS, or on `localhost`; a bare IP
  address will not do. Behind a proxy that changes the `Host` header, add your
  domain to `JAMMY_ALLOWED_ORIGINS`.
- **API keys**, named, with an optional expiry and full, chat-only or read-only
  access.
- **Signed-in devices**, each with its own sign-out, and **Log out everywhere**.
  With Notifications set up, you are told when somewhere new signs in.

If you lose your password or your authenticator and recovery codes, reset the
login from the host. It removes the account and all API keys, so the access
token signs in again:

```sh
docker compose exec jammy-core jammy-core reset-login
docker compose restart jammy-core
```

After 10 failed attempts from one address within 5 minutes, that address gets
`429 Too Many Requests` until the window ends, and wrong passwords are also
capped across all addresses. Behind Docker's port mapping or a reverse proxy,
every client can appear as the same address, so a lockout can also block you
briefly.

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
