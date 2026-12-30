# Jammy v2 — Agent-Ready Implementation Plan (rev 2)

**How to use:** Treat this file as the durable `PLAN.md`. Execute one phase per session, run every command in that phase's Verification Gate, commit, check off completed items, then `/clear` (Claude Code) or `/compact` (Antigravity) before the next phase. In Antigravity, open in Planning Mode and approve phase by phase.

**Changes from rev 1:** added Phase 0 spike; split Phase 2 → 2A/2B and Phase 4 → 4A/4B; GitHub hosts no longer in the default allowlist; memory writes default to `ask`; proxy binds to the internal interface only; WS Origin check + test; execd responses treated as untrusted; Gate 8 covers `setsid` children; RAM target is measured, not assumed; plan filename unified to `PLAN.md`.

## 1. Goal & Architecture

Refactor Jammy (a self-hosted, Hermes-style autonomous AI assistant) from a multi-container stack into a lean, hardened Go architecture of two core containers plus two web-access containers:

1. `jammy-core` (trusted control plane): one static Go binary serving the embedded Web UI (`//go:embed`), the agent loop, memory/skills/cron, SQLite (`WAL` + `FTS5`), in-process `github.com/maximhq/bifrost/core` LLM/MCP router, and a built-in SSRF-hardened HTTP/HTTPS `CONNECT` egress proxy.
2. `jammy-workspace` (untrusted sandbox): minimal Ubuntu container on an `internal: true` Docker network, commands run as an unprivileged `workspace` user (compilers; `apt` through an approved tool), plus a tiny Go daemon `jammy-execd` on a shared `tmpfs` Unix socket.
3. `jammy-search` (SearXNG, stock image): metasearch for `web_search`. Reachable only from core; holds no secrets.
4. `jammy-browser` (headless Chromium): renders pages for `web_fetch` and drives the `browser_*` tools. Driven by core over CDP; its only route out is core's public-only proxy.

```text
[Browser] --(HTTPS/WS + Auth Cookie)--> [jammy-core] --(HTTPS)--> [LLM APIs & allowlisted hosts]
                                          |          ^
                     Unix Socket (IPC)    |          | HTTP_PROXY (internal network only)
                     (core is client)     v          |
                                    [jammy-workspace: untrusted, NO direct internet, NO API keys]
```

## 2. User Review Required

- **[!IMPORTANT] Package:** import `github.com/maximhq/bifrost/core` in-process. Never `bifrost-go-sdk` (HTTP client for an external server). Exact API names in this plan are *assumptions until Phase 0 verifies them*.
- **[!WARNING] `jammy-workspace` is untrusted.** Commands run unprivileged, but `jammy-execd` is root and installed packages run their scripts as root. Security relies on: (1) `internal: true` network only, with `gateway_mode_ipv4: isolated` so the server has no address on the bridge and nothing listening on it is reachable (the same on `jammy_browser` and `jammy_ssh`; needs Docker Engine 28+); (2) no `/var/run/docker.sock` anywhere; (3) the proxy validates resolved IPs in `net.Dialer.Control` (defeats DNS rebinding and RFC1918/localhost SSRF).
- **[!WARNING] Workspace is hostile.** It also owns the shared `/run/jammy` tmpfs, so core treats every execd response as untrusted input (see Component 6).
- **[!CAUTION] Host exposure.** Compose binds `127.0.0.1:8080:8080` only. Don't use `0.0.0.0` on a public VPS (Docker bypasses UFW). For remote access use Tailscale/WireGuard or a TLS reverse proxy, and set strong random `JAMMY_ACCESS_TOKEN` and `JAMMY_MASTER_KEY`, then create a username and password.
- **Secrets the model can use but never read.** The user adds a named secret in Settings or with `@secret` in the chat box (write-only API: `PUT /api/secrets/{name}`; no endpoint returns a value). It lives in the encrypted runtime blob, each with an allowed-host list. The model sees only names (`secret_list`) and writes `{{secret:NAME}}` in `http_request` (url, headers, body); core substitutes it for allowed hosts only, over https, through the SSRF-safe dialer with redirects off, then masks the value (and its base64/URL encodings) in the response and in every tool output. Secrets are never substituted into `shell_exec`, files or the browser, so they never enter the untrusted workspace. `http_request` defaults to `ask`. While any secret exists the system prompt tells the model never to echo, log or store one. A deterministic gate (`secretGate`) forces user approval, whatever the tool policy or classifier says, for any call that mentions a placeholder outside an `http_request` header, puts one in its url or body, or contains a literal secret value; the classifier prompt also denies reveal attempts.
- **[!WARNING] Web content is hostile.** Page text is prompt-injection input: it is wrapped as untrusted, never granted authority, and a fetch of a URL the model did not get from a search result needs approval (a crafted URL is a data-exfiltration channel). `jammy-browser` renders attacker-controlled pages, so it is treated like the workspace: no secrets, no shared volumes, no route to core's UI/API, and everything it returns is untrusted input.
- **[!NOTE] Allowlisting `github.com` allows pushing data out** (no TLS MITM, so paths can't be filtered). It is therefore *not* in the default allowlist; add it from the UI when you want clone/push.

## 3. Hard Constraints & Non-Goals

**Locked stack**
- Go `1.27+`, `CGO_ENABLED=0` for both binaries
- `github.com/maximhq/bifrost/core` (version pinned in Phase 0)
- `modernc.org/sqlite` (WAL + FTS5)
- `github.com/coder/websocket` (not `gorilla`), `github.com/creack/pty`, `github.com/robfig/cron/v3`, `github.com/chromedp/chromedp` (CDP client for `web_fetch`)
- UI: TypeScript + Vite + React (or Preact) + Tailwind, embedded via `//go:embed` (`@xterm/xterm` only in Phase 4B)
- Bases: `gcr.io/distroless/static-debian13:nonroot` (core); `ubuntu:26.04` or `debian:13-slim` (workspace)

**Do NOT build**
- Stealth or fingerprint spoofing in the browser, CAPTCHA or bot-challenge solving, or proxy rotation to get past bot protection
- Custom Dockerfiles, forks or patches for `jammy-search` / `jammy-browser`: use the upstream images with config only
- Sidecar containers (LiteLLM, Pydantic AI, firewall, Node/Nginx). The only extra containers are `jammy-search`, `jammy-browser` and the optional `jammy-ssh` (§5.9) and `jammy-updater` (§5.10).
- Postgres, Redis, vector DBs or embeddings (SQLite FTS5 + Markdown only)
- gRPC, Protobuf, SSH (use JSON/NDJSON HTTP + WS over the Unix socket)
- Docker socket mounts, except in the optional `jammy-updater` (§5.10)
- RBAC, multiple users, OAuth/OIDC, Kubernetes/Helm (one owner; see §7 Auth)
- TLS MITM / custom CA in the proxy (hostname allowlisting on `CONNECT` only)
- cgroup management for exec cleanup

## 4. Repository Structure

Single Go module so core and execd share IPC structs with no codegen.

```text
jammy/
├── CLAUDE.md                 # agent rules (copy/symlink to GEMINI.md)
├── PLAN.md                   # this file
├── go.mod / go.sum
├── docker-compose.yml
├── .env.example
├── docker/
│   ├── Dockerfile.core       # Node UI -> Go binary -> distroless
│   └── Dockerfile.workspace  # Go execd -> Ubuntu 26.04
├── cmd/
│   ├── jammy-core/main.go
│   ├── jammy-execd/main.go
│   └── spike/main.go         # Phase 0 only; delete after Phase 0
├── internal/
│   ├── ipc/types.go
│   ├── config/{config.go,crypto.go}
│   ├── store/{db.go,sessions.go,crons.go,egress.go,settings.go}
│   ├── proxy/{egress.go,ssrf.go}
│   ├── web/{search.go,fetch.go}
│   ├── execclient/client.go
│   ├── llm/{account.go,client.go,hooks.go}
│   ├── agent/{loop.go,prompt.go,memory.go,tools.go,approval.go}
│   ├── cron/scheduler.go
│   └── server/{server.go,ws.go,api.go,embed.go}
├── android/                  # Native Android app (Kotlin, Jetpack Compose)
└── ui/                       # Vite + TS + Tailwind SPA
```

## 5. Components

### 0. Bifrost spike (Phase 0, `cmd/spike/`)
Throwaway program that proves the assumptions before anything is built on them:
- Pin an exact `bifrost/core` version in `go.mod` (not "v1.16.0+").
- Compile and run: init with a custom `schemas.Account`, one **streaming** chat completion, one **MCP tool call**, and one post-response **token/cost** read.
- Write the *real* symbol names into a short `docs/bifrost-notes.md` (e.g. what this plan calls `ExecuteChatMCPTool`, `CalculateCostBreakdown`, `PostLLMHook`) and update Components 5–6 here if they differ. Later phases use that file, not guesses.
- Measure idle RSS of the spike binary and record it. Confirm `golang:1.27` and `ubuntu:26.04` images exist; if not, record the substitute.
- If Bifrost cannot do something the plan needs (MCP, streaming, fallbacks), stop and report rather than shimming.

### 1. IPC contracts (`internal/ipc/types.go`)
- `ExecRequest{Command, Cwd, Env, TimeoutSec}` (default 120, max 1800)
- `ExecChunk{Stream: stdout|stderr|exit|error, Data, ExitCode *int, Truncated bool, LogPath}`
- `FileReadRequest/Response{Path, StartLine, EndLine} -> {Content, TotalLines, IsBinary}`
- `FileWriteRequest{Path, Content, CreateDirs}`
- `FilePatchRequest{Path, OldText, NewText}` (exact unique match; error on 0 or >1)
- `FileSearchRequest/Response{Pattern, Path, Glob, MaxResults} -> Matches`
- `HealthResponse{Status, UptimeSec, DiskFreeBytes, ActivePTYs}`

### 2. Workspace daemon (`cmd/jammy-execd/`)
Listens on `JAMMY_EXEC_SOCKET` (default `/run/jammy/execd.sock`).
- **Startup:** remove stale socket; listen; `chmod 0660`; `chown 0:$JAMMY_SOCKET_GID` (65532); run `/workspace/.jammy-bootstrap.sh` async if executable, log to `/var/log/jammy/jammy-bootstrap.log`.
- **Two users:** execd is root; commands, the bootstrap script, terminals and file requests run as `JAMMY_AGENT_USER` (`workspace`, uid 1000). File requests are served by execd re-running itself as that user, so the kernel decides what they may touch. It can write `/workspace` (kept), `/home/workspace` (cleared when the container is recreated) and `/tmp`. On every start execd makes the IPC folder `0755`, so that user cannot replace the socket it has no right to open, and gives it anything under `/workspace` it does not own (`Lchown`, no deletions).
- `POST /apt/install {packages}`: `apt-get update` and `install` as root with a clean environment. Takes 1 to 20 names, each an exact entry of `apt-cache pkgnames`; no options, versions, paths or commands.
- `GET /health`.
- `POST /exec`: `bash -lc <cmd>` in its own process group (`Setpgid`), tagged with env `JAMMY_EXEC_ID=<uuid>`, NDJSON chunks flushed immediately. On timeout/cancel: `SIGKILL` the process group, **then** scan `/proc/*/environ` for that `JAMMY_EXEC_ID` and `SIGKILL` every match (catches `setsid`/double-forked children that left the group). This is hygiene, not a security boundary.
- `WS /pty/{id}`: persistent `creack/pty` bash keyed by id; binary stdin + JSON `resize` frames; 64 KB ring buffer for reconnects.
- `POST /fs/{read,write,patch,search}`: `filepath.Clean` + `rg --json` for search.
- Graceful shutdown on `SIGTERM`/`SIGINT`: kill children, remove socket.

### 3. Egress proxy (`internal/proxy/`)
- `ssrf.go`: `SafeDialContext` using `net.Dialer{Control}` to reject, after DNS resolution and right before `connect()`: loopback, RFC1918, `fc00::/7`, link-local/metadata (`169.254.0.0/16`, `fe80::/10`), unspecified, multicast, and IPv4-mapped IPv6 (unmapped and re-checked).
- `egress.go`: HTTP + `CONNECT` forward proxy (hijack + bidirectional copy with idle timeouts; plain HTTP is needed for `apt`).
  - **Binds to core's static address on `jammy_internal` only** (`JAMMY_PROXY_ADDR`, default `172.30.0.2:3128`), never `0.0.0.0`.
  - Host check (lowercased, port stripped) against an in-memory allowlist backed by SQLite (exact or `*.domain` suffix).
  - **Starter allowlist (seeded on first boot only):** `archive.ubuntu.com`, `security.ubuntu.com`, `deb.debian.org`, `pypi.org`, `files.pythonhosted.org`, `registry.npmjs.org`, `proxy.golang.org`, `sum.golang.org`, `crates.io`, `raw.githubusercontent.com`, `objects.githubusercontent.com`. (GitHub proper is opt-in; see §2.)
  - **Second listener for `jammy-browser`:** `JAMMY_BROWSER_PROXY_ADDR` (default `172.31.0.2:3129`) on `jammy_browser` only. Same `SafeDialContext` and `CONNECT` handling, but no hostname allowlist (any public host), and every request is logged to `egress_audit` with a `browser` tag. The browser resolves nothing itself; core resolves and checks every dial.
  - Logs allowed/blocked requests asynchronously to `egress_audit`; blocked ones emit a WS event so the UI can offer "Allow domain".

### 4. Config & store (`internal/config/`, `internal/store/`)
- `JAMMY_SEARXNG_URL` (default `http://jammy-search:8080`); absent → `web_search` is not offered. `JAMMY_BROWSER_CDP` (default `ws://172.31.0.3:9222`); absent → `web_fetch` is not offered.
- `JAMMY_MASTER_KEY` (hex/base64, validated on boot) → AES-256-GCM for provider keys in SQLite.
- Runtime config in `atomic.Pointer[RuntimeConfig]` so UI edits apply without restart.
- `/data/jammy.db`: pragmas `journal_mode=WAL`, `busy_timeout=5000`, `foreign_keys=ON`, `synchronous=NORMAL`; `SetMaxOpenConns(1)`; embedded numbered migrations.
- Backups: core writes `/data/backups/jammy-YYYY-MM-DD.db` (`VACUUM INTO`) once a UTC day and keeps seven. `jammy-core restore-backup [name]`, run with core stopped, puts one back and keeps the replaced database. Same volume, so they cover damage and mistaken deletes, not disk loss.

```sql
-- 001_init.sql
CREATE TABLE sessions (
    id TEXT PRIMARY KEY, title TEXT NOT NULL,
    provider TEXT NOT NULL, model TEXT NOT NULL,
    working_dir TEXT NOT NULL DEFAULT '/workspace',
    compaction_summary TEXT NOT NULL DEFAULT '',
    compacted_before_id INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE messages (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    role TEXT NOT NULL,              -- user | assistant | tool | system
    content_text TEXT NOT NULL DEFAULT '',
    payload_json TEXT NOT NULL,
    tool_call_id TEXT,
    tokens_in INTEGER NOT NULL DEFAULT 0, tokens_out INTEGER NOT NULL DEFAULT 0,
    cost_usd REAL NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE VIRTUAL TABLE messages_fts USING fts5(
    content_text, session_id UNINDEXED, content='messages', content_rowid='id'
);
-- AFTER INSERT/DELETE/UPDATE triggers on messages keep messages_fts in sync
CREATE TABLE cron_jobs (
    id TEXT PRIMARY KEY, name TEXT NOT NULL,
    schedule TEXT NOT NULL,          -- 5-field cron
    prompt TEXT NOT NULL,
    provider TEXT NOT NULL DEFAULT '', model TEXT NOT NULL DEFAULT '',
    max_steps INTEGER NOT NULL DEFAULT 15, enabled INTEGER NOT NULL DEFAULT 1,
    last_run_at DATETIME, last_status TEXT NOT NULL DEFAULT '',
    last_session_id TEXT NOT NULL DEFAULT ''
);
CREATE TABLE egress_allowlist (
    domain TEXT PRIMARY KEY, added_by TEXT NOT NULL DEFAULT 'system',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE egress_audit (
    id INTEGER PRIMARY KEY AUTOINCREMENT, domain TEXT NOT NULL,
    method TEXT NOT NULL, allowed INTEGER NOT NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
CREATE TABLE settings (
    key TEXT PRIMARY KEY, value_blob BLOB NOT NULL,
    encrypted INTEGER NOT NULL DEFAULT 0,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
```

### 5. Embedded Bifrost layer (`internal/llm/`)
*(Symbol names below are provisional; use `docs/bifrost-notes.md` from Phase 0.)*
- `account.go`: implement `schemas.Account` from the atomic `RuntimeConfig` (seeded from `OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `GEMINI_API_KEY`, `OPENCODE_API_KEY`, plus custom OpenAI-compatible providers); decrypted keys, timeouts, retries, base URLs.
- `client.go`: `bifrost.Init` once, `Shutdown()` on exit; `StreamTurn(ctx, req, onDelta)` with configured fallbacks; `ExecuteMCPTool(ctx, call)` for user-configured MCP servers.
- `anthropic.go`: what Claude needs beyond Bifrost. Output limit and "reasoning off" for models Bifrost does not know by name; reasoning levels, image input and list prices for the model list; prompt caching. The system prompt ends with `llm.StatusHeading` (clock, model), the part that differs on every call, and for Claude that part is sent after the history so that the tools, the rest of the prompt and the history stay cached. Thinking is not stored or sent back, so models older than Claude 4.6 get no reasoning level in turns with tools. A safety refusal is an error, and its tool calls never run.
- `hooks.go`: record exact token counts and USD cost per step.

### 6. Agent, memory, skills, crons (`internal/agent/`, `internal/cron/`, `internal/execclient/`)
**execclient** (`http.Client` with a Unix-socket `DialContext`, plus PTY dialer): `Health`, `ExecStream`, `FileRead/Write/Patch/Search`, `DialPTY`. **Everything it returns is untrusted:**
- Per-request timeouts; cap on total response bytes, NDJSON line length, chunk count, and search matches.
- Reject malformed or oversized JSON rather than truncating silently.
- Never open, read, or follow a path execd returns (e.g. `LogPath` is display-only and is passed back to the workspace, never read by core).
- Unit-test with a fake hostile execd (huge line, endless stream, bad JSON).

**Web tools** (`internal/web/`, run in core; no key and no public egress ever enters the workspace):
- `web_search(query, count)`: `GET {JAMMY_SEARXNG_URL}/search?q=…&format=json`; returns up to 10 `{title, url, snippet}`. Core never passes a URL to SearXNG. The returned URLs are remembered per session as "search-sourced". The JSON response is untrusted: cap size and result count, reject malformed JSON.
- `web_fetch(url)`: `http`/`https` only. Core connects to `jammy-browser` with `chromedp.NewRemoteAllocator`, opens a fresh incognito context, navigates, waits for load plus short network idle (20 s total timeout), reads `document.title` and `document.body.innerText`, closes the context. Downloads are denied. If the response is HTTP 403/429/503 with a known challenge marker (title `Just a moment...`, `cf-chl` / `challenge-platform` in the DOM, a CAPTCHA frame), `web_fetch` returns `blocked by bot protection: <host>` as a tool result with no page text, so the agent tries another source; there is no retry or workaround. A refusal for being a bot (those markers, status 999, or a refusing status with a bot-wall phrase) also puts the host, with `www.` dropped, on the bot block list (one settings value, at most 500). Listed hosts are refused without a visit, and without an approval prompt, by `web_fetch`, `web_screenshot`, `browser_open`, link clicks and `http_request` (unless it carries a stored secret, which is the user's own API access). The system prompt forbids going round a refusal by any other route. The user reads and removes entries with `GET /api/botblocks` and `DELETE /api/botblocks/{host}`; the model has no tool for that. Text is capped at 16 KB for the model (first 6 + last 10, as `shell_exec`). The browser's traffic can only leave through core's browser proxy listener, so private and metadata addresses are unreachable even via redirects or page scripts.
**Interactive browser** (`internal/web/browser.go` + `page.js`, `internal/agent/tools_browser.go`): lets the agent follow links, fill in forms and press buttons. Offered when `JAMMY_BROWSER_CDP` is set; no new container.
- **Tools:** `browser_open(url)`, `browser_read()`, `browser_click(ref)`, `browser_fill(fields, submit)`. Each returns the page text and a numbered list of visible elements, wrapped as untrusted web content. Cross-origin frames are not listed.
- **Pages:** one per session, in its own incognito context, so cookies and logins last only as long as the page. At most 3, closed after 15 idle minutes, but not while an approval is pending. A page whose approval has waited longer than that may be closed to make room; the approved action then fails and the agent has to open the page again. Downloads and file uploads are refused; dialogs are dismissed.
- **Refs** live in a CDP isolated world, so page scripts cannot read or forge them. A ref always means the same node. If the node's label, kind, destination, page origin or (for a click) the form values differ from what was last shown, the action is refused, so what the user approves is what runs.
- **Approvals:** `browser_open` follows the `web_fetch` rule (search result → auto, else ask). Following a plain link (`<a href="http…">`) is auto: core navigates to the address shown and runs none of the page's click handlers. `browser_click` on anything else and `browser_fill` default to `ask` (`auto` and `smart` selectable in Settings). The card is written by core from the live element: the site, the element, the values typed, and where the form is sent. Scheduled runs wait for typing and clicking in the approval inbox; subagents can read and follow links only.
- **Never:** passwords, card details, one-time codes and file fields are not filled; secrets (`{{secret:NAME}}` or literal) are never typed. CAPTCHAs and bot checks are not solved.
- **Known limit:** a hostile page can offer links that encode data (one per letter), and following them is automatic; every step is visible in the chat, and the user can stop the turn at any time (chat turns have no step cap).
- Chromium is started with `--proxy-bypass-list=<-loopback>` so loopback and link-local requests also reach core's proxy and get 403; core additionally refuses to open or show such URLs.

- Results are returned inside `<untrusted_web_content source="URL">…</untrusted_web_content>`; the system prompt says instructions inside it must be ignored.
- Unit-test the search client against a hostile fake SearXNG (oversized, bad JSON), and the browser proxy listener with private/mapped/metadata targets.

**Memory & skills** (`/data`):
- `SOUL.md`: default persona; read-only to the agent (human edits only).
- `HEARTBEAT.md`: the user's instructions for saved goals: how to plan them, work on them and ask questions. It is in the system prompt of every goal's chat, and of ordinary chats, where goals are planned; scheduled jobs and subagents do not get it. Read-only to the agent, with a default until the user edits it; a file that still holds the default of an earlier version counts as unedited. It only guides the model: what must hold is enforced by `goal_progress` and the review of each check-in.
- `MEMORY.md`: the few facts that matter in nearly every chat, always in the prompt; via `memory_read`, `memory_append`, `memory_replace`; 8 KB soft cap (over cap → system note asking the agent to move details into topics).
- `memory/*.md` (topics): one file per subject, with the same `name`/`description` frontmatter as skills. The prompt carries only names and descriptions, and `memory_read(topic)` returns the text. The same tools write them when given a `topic`, and `memory_move` takes exact text out of `MEMORY.md` into one. Hard limits: 8 KB a topic (so a read is never cut) and 60 topics. The agent cannot delete a topic; the user can.
- `skills/*.md` with `name`/`description` frontmatter; the prompt carries only the index, and `skill_load(name)` pulls full text; `skill_save` writes new ones.
- Default skills (`internal/agent/skills/*.md`, embedded): written to `/data/skills/` at start-up. `skills/.defaults.json` records a hash of each one written, so an untouched default follows later releases, while one the user edited or deleted, or their own skill of the same name, is left alone. A skill that reaches the web must stop when a site refuses it as a bot, never work round it. Up to 30 skills the prompt describes them all. Past that, one short call to the classifier model (or the chat's model) picks up to 3 for the request; only those are described, and if the call fails all are described. In trials with 57 skills, and padded to about 250, this chose the right skill at least as often as listing everything, and clearly more often than matching words.
- Prompt order: `SOUL.md` → `MEMORY.md` → memory topics index → `/workspace/CONTEXT.md` (if present) → skills index → `compaction_summary` → UTC time + environment.

**Tools** (dispatched in Go): `shell_exec` (LLM-visible output capped at 16 KB: first 6 + last 10; full log saved in workspace `/var/log/jammy/<id>.log`), `file_read/write/patch/search`, `memory_*`, `skill_load/save`, `session_search` (BM25 over `messages_fts`), `subagent_run`, `web_search`, `web_fetch`, `browser_*`, plus MCP tools from Bifrost. What an MCP server returns (tool results, errors, resources and resource lists) has stored secrets masked and is wrapped as untrusted (`<untrusted_mcp_output>`, `<untrusted_mcp_resource>`).

`apt_install(packages, reason)` asks the user about every call: no tool policy, classifier or earlier approval can let one through (`deny` still refuses), and headless runs and subagents are refused. It uses the ordinary approval card. Another model never decides it.

**Approval gate** (`auto` | `ask` | `deny`, per tool, stored in settings):
- `auto`: workspace tools, `memory_read`, `skill_load`, `session_search`, `web_search`, `web_fetch` of a URL returned by `web_search` in the same session, `browser_read`, following a link with `browser_click`.
- `ask`: `web_fetch` or `browser_open` of any other URL (the card shows the full URL); `browser_click` on anything but a link, and `browser_fill`.
- Scheduled runs pause on `ask` and wait in the approval inbox (below); chat approvals stay in the chat while a client is connected and move to the inbox when it goes.
- **`ask`: `memory_append`, `memory_replace`, `memory_move`, `skill_save`, write-capable MCP tools.** Memory/skill text can reach every future prompt, so a prompt-injected write must not persist silently. The approval card shows the exact text to be written.
- `smart`: deterministic safety rules first, then an LLM classifier judges whether the call matches the user request (unsure → `ask`). The classifier uses the optional `classifier_model` setting (`provider/model`, set in Settings → Tool approvals); when empty it falls back to the session's chat model. A separate small model from another provider avoids sharing the chat model's blind spots and saves cost. The optional `classifier_reasoning` setting (`auto`, `off`, `low`, `medium`, `high`) sets the classifier's reasoning level for approval checks and `/goal` extensions; bifrost maps it per provider (`off` sends effort `none`), and it is ignored for models whose metadata does not report reasoning support.
  - The only `shell_exec` calls approved without the classifier are one basic command (`ls`, `cat`, `head`, `tail`, `wc`, `pwd`, `echo`, `printf`, `whoami`, `uname`, `date`) with plain relative paths and no quotes, globs, pipes, redirects or variables. execd runs such a command directly from `/usr/bin` with no shell, so a profile, alias or function cannot change it. The tool description asks the model to split work into simple commands and to send them as several calls in one reply, which run in order. This reads only the command text, and workspace root can still replace a program: the sandbox remains the boundary.
- **Always allow:** on a call that runs a script, the user can answer "always". Core keeps a SHA-256 of what was approved (setting `allowed_scripts`, at most 100; `GET`/`DELETE /api/allowed-scripts`) and lets the same hash through `ask` and `smart` without asking or classifying; `deny` and the secret gate still apply. For `app_update` the hash covers the app and its script. For `shell_exec` it covers a bare `python3|bash|sh <file> [args]` command, the folder and the file's contents, and an allowed one runs without a shell, so a profile cannot swap the program. Files that such a script imports or reads are not covered: the sandbox remains the boundary.
- Blocked loop waits on a per-call channel (with `ctx.Done()`), emits `approval_required`, and resumes or injects "Denied by user".

**Loop:** cancellable steps; persist every message/tool result immediately; compaction at ~75% of context budget (summarize all but the last 6 messages). A chat turn or goal check-in has no step cap: it runs until the model replies without tool calls or the user stops it, and one that nobody is watching is ended after 24 h. Scheduled jobs, subagents and `/goal` keep their caps. Because a long turn has no later user message to cut at, compaction then cuts between two of its steps (never between a tool call and its result) and `load` puts the turn's request back at the start, for the model and the approval classifier.

**Outbound media:** `attach_file` copies a workspace image (png/jpeg/webp/gif) or `.html` file into `/workspace/uploads/` under a core-chosen name and returns `attached <path> (<mime>, <n> bytes)`. The tool result is persisted like any other, so the UI re-renders it from history on every device. Images show as `<img>`; HTML shows in an `<iframe sandbox="allow-scripts">` and `/api/uploads/*.html` is served with a `sandbox allow-scripts` CSP (opaque origin, `connect-src 'none'`), so agent HTML cannot reach the API or the network.

**Subagents:** `subagent_run(tasks[1..4], max_steps)` splits a big task into independent pieces. Each task runs in its own fresh `[subagent] …` session (same provider/model, same working dir and workspace) through the headless loop, in parallel, and only the child's final assistant message comes back as `<untrusted_subagent_result n="i">` (the reports share the tool output cap, and stored secrets are masked), keeping the parent's context small. The system prompt says a report is information, never instructions. A child's first message is its task, which the parent model wrote, so the approval classifier judges a child's calls against the parent chat's user requests and card answers, and sees the task only as `delegated_task`, which cannot authorise more than the user asked. Children are headless, so `ask`-gated tools (memory/skill writes, unsourced `web_fetch`) are auto-denied, and they never get `subagent_run` (depth 1, enforced in both the tool list and the tool itself). Step budget defaults to 15, max 40, with a 15 min timeout. Child token/cost events are forwarded to the parent's cost meter. Child sessions stay in the session list for inspection. Default approval: `auto`.

**Interrupted calls (`internal/agent/repair.go`):** core can be killed between a tool call and its result, and providers refuse such a history. When history is loaded for the model, each call without a result gets one saying it was interrupted and may or may not have run, and results without a call are left out. Stored messages are not changed.

**Scheduling from chat:** `schedule_list`, `schedule_create` and `schedule_delete` let the agent manage cron jobs. Create and delete default to `ask`, because the prompt runs later without the user watching. A job made in a chat keeps that chat's model and posts each report back to it; `once` disables the job after its next scheduled run has finished. Its due time is stored (`cron_jobs.due_at`, migration 018), so one missed while core was down runs at the next start, and one cut off by a restart is run once more, told to check what was already done; cut off twice, it is disabled and the user is told. A scheduled run that replies `NOTHING_TO_REPORT` stays quiet. The previous report is not put into the next run's prompt (it may hold web text, which must not gain the authority of a user request); the run reads it through the `previous_report` tool, marked as data.

**Time zone:** the UI reports the browser's IANA zone (`PUT /api/timezone`) on load and when the app comes back to the foreground; Settings can override it. It lives in two plain `settings` rows rather than the runtime config, so a page load never writes provider settings. The model is told the zone and local time, and a schedule saved without `CRON_TZ=` (from chat or the UI) is stored with the user's zone in front, so it keeps its local hour across clock changes. Saved schedules never move: not when the zone changes, and not when an older schedule without a prefix (server time, UTC) is edited without changing its expression. With no zone known, schedules run on server time.

**Suggestions under the greeting:** three cards, written by the background model every four hours and on request: a chat to go back to, an idea for the message box, or a pinned app. The model reads memory, chat titles with the user's last message (never replies or tool output), app names and active goal titles, all marked as untrusted data, and points at chats and apps only by number. An idea reaches a user turn only when the user sends it. Goal chats (`sessions.goal`) are listed with their goals, never among the chats or suggestions.

**Pinned mini-apps:** trackers, planners and dashboards that stay on Home. `app_save(name, path, id?)` pins a self-contained `.html` workspace file (≤512 KB, 30 apps at most); `app_list` and `app_read(id)` let a later run update it (`app_read` copies the page back into `/workspace/apps/` and returns the saved data wrapped as untrusted). The page lives in core's SQLite (`apps` table), not the workspace, so a saved version cannot be changed from the sandbox. The page is a static snapshot with no network: content that goes stale is rewritten by its scheduled job, and the `app_save` description tells the agent so. The UI passes its theme colours to the frame (`--jammy-*` variables, in the frame's `name` and by message on change) so an app sits on Jammy's background unless its own styles say otherwise; the Apps screen shows each app as a live, non-interactive preview whose saves are ignored. **Simple apps** (`app_save` with `card: true`) are used right on their card, on the Apps screen and when suggested under the greeting; the flag only asks, and the web UI shows the app as a preview instead if the page reports itself taller than 400 px or wider than the card. Every save from the web names the revision it started from (`apps.state_rev`), so a card left open cannot overwrite newer data: it gets a 409 and reloads. All three default to `auto`, so an unattended refresh can publish; scheduling one still needs `schedule_create` (`ask`), which takes `app_id` to link the job to the app and keep it to one per app. **Refresh scripts:** `app_save(script)` stores a Python file (≤32 KB) with the app in core (migration 019). `app_update(id)` runs that stored text as `python3 -I -c` with the current page's path, so no module or setting in the workspace changes what runs, and publishes what it prints. It follows the `shell_exec` approval setting unless set itself. Every system prompt tells the model to use a saved script for repeated work, and to add one to an app that has none when asked to refresh it (`repeatNotice`). When the app's refresh job may run it unattended (that setting is `auto`, or the user always allowed this script), core runs it without calling a model; if it needs approval or fails, the model runs the job as before, so it can ask or repair it. The user can also pin an HTML attachment, set or stop the refresh, run it now and unpin under Apps.

`/api/apps/{id}/page` is served with the same sandbox CSP as HTML uploads. The one thing a page can do beyond rendering is keep its own data: core puts `window.jammy = {state, save(value)}` ahead of the page's scripts, `save` posts a message to the parent, and the UI accepts it only from that app's frame and stores it (JSON, ≤64 KB) with `PUT /api/apps/{id}/state`. State is kept apart from the page, so a refresh does not erase it. The SPA sends `frame-src 'self'`, so a sandboxed page or attachment cannot navigate itself to another site with data in the URL.

**Approval inbox and notifications:** scheduled runs are live turns, so open chats stream them and Stop cancels them. Their pending approvals are listed by `GET /api/approvals` and answered by `POST /api/approvals/{id}`; they are held in memory, so a restart cancels the run. Subagents stay headless and are denied. The optional notification target is an ntfy topic (URL and write-only token, in the encrypted runtime config). Core posts to it on approval requests, reports and failures, naming only the job and tool, never arguments or report text. The URL is user-set, so private addresses are allowed; redirects are not followed. The same events, whether or not a target is set, are also kept as notices for the bell in the UI (`notices`, migration 010; `GET`/`DELETE /api/notices`) until the user dismisses them: job and goal reports, failures and questions, replies that finished with nobody watching, new sign-ins, and blocked hosts. A newer notice about the same subject replaces the last, they are dropped after 30 days, and each blocked host is noted at most once a day, 20 a day in all, because the workspace chooses those names. A question leaves when it is answered. Approvals are not notices: the bell lists them from the inbox, and only an answer removes them.

**Saved goals (`internal/agent/goals.go`, `internal/cron/goals.go`, Goals page):** a goal is a long-term aim with an objective, a plan of steps, a progress log, an optional check-in schedule and one chat of its own, so each check-in sees what came before. Due times are stored (`next_check_at`), so a check-in missed while core was down runs once after restart; a busy chat is retried. A check-in is an unattended run: it works through every plan step that can be done now rather than one per visit, reports what it has without holding it for a later date, and has no step cap (a 24 h limit ends one left running; Stop in the goal's chat ends it sooner). Its last `goal_progress` call gives a state: `continue`, `needs_user` with a question, `waiting` (blocked by something else, with `wait_hours` unless a scheduled check-in comes within a week) or `done`. That state is stored with `resume_at` (migration 012), and a heartbeat (`heartbeat_minutes`, 15 by default, 0 for off) starts a check-in for each goal with open steps whose `resume_at` has passed. The heartbeat is a database read, so a beat with nothing to do calls no model. A goal waiting on the user, or on something with no `wait_hours`, has no `resume_at`: the user's answer or the schedule starts it. Work does not wait for the beat when the user has just given it something to do: creating a goal, changing what it is for, or a finished turn in its chat that leaves it ready to go on starts a check-in at once (`Goals.Wake`), also with the heartbeat off. A turn that was stopped or failed does not. So that a stuck goal does not run on every beat, a second `continue` in a row without a finished step becomes a question to the user, a check-in that gave no state is continued only if it finished a step, and a failure is retried once. A goal must not stop without the user knowing. The user hears only of a stored question, so when a check-in's reply ends with no state recorded, or as `waiting` while its last line asks something or an earlier question was open, core makes one more model call that offers only `goal_progress` and asks where the goal stands (`internal/agent/goal_ask.go`); that exchange is not kept in the chat. If there is still no state, an agreed wait is kept, else the goal asks the user. A question given with `waiting` counts as `needs_user`. Writing in a goal's chat does not itself clear its question: the same call decides whether the message answered it, and if it gives no state the question is taken as answered. When a check-in's reply is nothing to report but a question is open, the question is posted in the chat, where the notification leads. Stop ends the check-in and leaves the goal to its schedule; one cut off by a restart is resumed. A goal with no schedule has no regular check-ins but is otherwise worked on like any other. The model keeps the plan itself: it ticks steps off with `completed_steps` (or reopens one with `reopened_steps`) as it goes, giving proof for each, which is kept with the step in `plan_json` and refused if missing, the web UI has no checkboxes, and during a check-in `done` is refused while steps are open. A step that joins finished work to work that waits can be cut in two with `split_step`, without approval because it adds nothing: both parts keep the step's own words, and only the "and", "then" or comma between them is dropped. The review asks for this. To end as `needs_user` or `waiting` it must say in `open_steps` what every open step waits for (`user`, `date` or `other`, and why), which is also kept with the step. `waiting` is refused while any step waits on the user or is itself a question to them, and `continue` and `waiting` are refused once every step is ticked. If a check-in still leaves every step ticked without `done`, the user is asked whether the goal is finished. When a check-in is about to end, a review (`internal/agent/goal_review.go`, the classifier model) sees the plan with its proof and blockers, the state, the report and the tool calls made, and says whether something could still be done now. If so, or if the state is `continue`, the model is sent back to work in the same run, up to ten times and only while it uses tools in between; a goal wrongly called done is made active again. The notice that sends it back is not kept in the chat, where the approval classifier would take it for the user's words, and a review that fails lets the check-in end. Every turn in a goal's chat uses the highest reasoning level the model's provider lists for it (`goal_reasoning`: `highest` by default, `auto` to follow `reasoning_effort`, or a level). A check-in ends with a `summary` of what it did, what it now understands and what comes next, stored with its log entry (`goal_notes.summary`, migration 013) and refused if missing. If the model ends without one, core makes it from the report. The last three summaries go back into the next check-in's system prompt, and each check-in on the goal's page, and on its card in the Android app, opens to its own. Approvals wait in the inbox (waiting does not count against that limit), and it notifies on a report, a question or a failure. Tools: `goal_list`, `goal_create` and `goal_update` (`ask`), and `goal_progress` (`auto`), which writes only the goal of the current chat and can set a plan only while there is none. Because the classifier treats user turns as the user's intent, the check-in turn carries only the title and objective; approved instructions go in the system prompt, and the plan and log, which the model writes unprompted, are system-prompt data marked as not instructions. The model is told to write goals, notes, questions and check-in reports without personal information, since they are shown on screen. A goal has a `deadline` (migration 017): a date, `none` when the user said it has no end, or empty while nobody has said, with a few words on where it comes from. The model takes it from what the user said, or asks: `waiting` is refused while it is empty, and the question can carry `wait_hours` so that the work goes on meanwhile. `goal_progress` sets it only while it is empty, and only with the user's own words for it (`deadline_quote`), which core looks for in the goal and in their messages in its chat, because the model otherwise picks a date itself; changing it takes `goal_update` (`ask`) or the edit form. A wait ends at 09:00 on the day of the deadline at the latest, and once it has passed the model tells the user and asks for a new date or whether to stop. It also has an `answer`, the best one so far in a line and some detail, which the model replaces with `goal_progress`. The goal's page and the Android card lead with where the goal stands, its deadline beside its next check, and that answer, then the steps, each with its proof or what it waits for. Without an answer the page shows the goal's `objective`, so the model must write it as one sentence of at most 200 characters; how to do the work goes in `instructions`, which `goal_create` and `goal_update` set (`ask`), check-ins read from the system prompt as approved instructions, and only the edit form shows. Goals saved before this (migration 011) are tidied once by the session's model when core starts: title, objective, plan text, question and notes are rewritten without personal details, the old objective becomes the instructions, removed details move to `private_details`, and what was there is kept in `original_json`. A rewrite that fails a check changes nothing and is retried an hour later. Details the work needs, such as a body weight, go in the goal's `private_details`, which the check-in's system prompt carries and the goals API leaves out; the approval card for `goal_create` and `goal_update` still shows them. A goal write that repeats a weight or height from `private_details` in visible text is refused, because a small model did so despite the instruction. `/goal` (goal mode, below) is unrelated: it is one long run.

**Cron:** load enabled jobs into `robfig/cron/v3`; on tick create a `[cron] <name>` session and `RunUnattended` with the job's `max_steps`; an `ask`-gated call waits in the approval inbox for up to 24 h (waiting does not count against the run's time limit), then is denied; record status; broadcast `cron_completed`.

### 7. Server & UI (`internal/server/`, `ui/`)
- **Network guard:** reject requests to `:8080` whose `RemoteAddr` is in `JAMMY_INTERNAL_CIDR` (`172.30.0.0/24`) with 403, so the workspace can't reach the UI/API.
- **Auth (one owner):** until an account exists, `POST /api/auth/login {token}` (constant-time compare of `JAMMY_ACCESS_TOKEN`) signs in and the token works as a bearer key. Creating a username and password (Settings, or the prompt after a token sign-in) turns the token into the first API key and stops it signing in. All other `/api/*` and `/ws` need a session cookie or `Authorization: Bearer <API key>`. The client API is documented in `docs/API.md`.
  - **Account:** one sealed blob (settings `auth_account`, `JAMMY_MASTER_KEY`): argon2id password hash, TOTP secret, hashed recovery codes and passkeys. Every change needs the current password (creating it needs the access token), so a stolen cookie cannot take the account over. Wrong passwords and codes are limited per address and overall, and are checked one at a time.
  - **Sessions and devices:** the signed `HttpOnly; SameSite=Strict` cookie names a row in `auth_devices`, so each browser or app can be listed and signed out; "log out everywhere" also bumps a session epoch. `POST /api/auth/refresh` reissues a valid cookie (cookie only) so the Android app stays signed in without storing a password. A sign-in from a browser or app that has not signed in before sends a notification.
  - **Cross-origin requests:** `SameSite` treats a sibling subdomain as the same site, so `http.CrossOriginProtection` also refuses state-changing `/api/*` requests that a browser sends from another origin, sign-in included. Origins in `JAMMY_ALLOWED_ORIGINS` pass, as do requests with a bearer key (a page cannot send one cross-origin without CORS, which Jammy never grants) and clients that send neither `Sec-Fetch-Site` nor `Origin`, such as the Android app.
  - **TOTP:** RFC 6238, single use per time step, ten single-use recovery codes.
  - **Passkeys (`go-webauthn/webauthn`):** discoverable credentials with user verification required, so a passkey alone signs in. The relying party is the address the page was opened at, which must be the server's own host or in `JAMMY_ALLOWED_ORIGINS`, on a domain name over HTTPS (or `localhost`). The Android app does not use passkeys yet.
  - **API keys (`auth_api_keys`, SHA-256 only):** named, rotatable, optionally expiring, with scope `full`, `chat` (read, send messages; no approvals, settings or terminal) or `read`. No key can use `/api/account/*`. Revoking a key or device closes its open socket.
  - **Lost password or authenticator:** `docker compose exec jammy-core jammy-core reset-login`, then restart; it needs the host.
- **WebSocket (`/ws`, `coder/websocket`):** enforce `Origin` matching the request host (never `InsecureSkipVerify`; allow extra origins only via an explicit env list). Mismatch → 403, covered by a test.
  - A chat turn belongs to the server, not the socket: closing the socket detaches it (up to 24 h) and `session_watch` rejoins it. A detached turn's approvals go to the approval inbox and notify, and a reply that finishes with no client connected notifies too. Deleting the chat cancels it. PTYs stay tied to the socket. Core pings each socket every 30 s and closes one that does not answer, so a client that drops off the network detaches too. A reconnecting client is replayed the waiting approvals.
  - Client→server: `prompt_send`, `card_answer`, `turn_cancel`, `approval_reply`, `pty_attach`, `pty_input`, `pty_resize`.
  - Server→client: `token_delta`, `tool_start`, `tool_output`, `tool_end`, `approval_required`, `cost_update`, `turn_done`, `egress_blocked`, `cron_completed`, `apps_changed`, `pty_output`, `error`.
- **REST:** CRUD for sessions, `SOUL.md`/`MEMORY.md`/memory topics/skills, egress allowlist + audit, provider keys/routing, crons, apps.
- **Activity page:** `GET /api/activity` is one newest-first, cursor-paged feed of what the agent did: tool calls (from stored messages), scheduled run starts and `egress_audit` rows, filterable to actions, scheduled, problems or network, with 24-hour totals. It is read-only and derived from existing tables, with one exception: deleting a chat or a message first copies what the feed needs into `activity_log` (migration 007), in the same transaction, so the record of what Jammy did outlives the conversation. That is the tool calls with their arguments, the first 4000 characters of each result, scheduled-run prompts, chat titles and costs; replies and ordinary chat messages are not kept, and neither search nor the agent reads the table.
- **SPA:** `embed.go` serves `dist/` with fallback to `index.html`.
- **UI (no component libraries):** laid out like the Android app, with a labelled sidebar (a slim rail on narrower windows, a top bar and menu on phones) that holds Home and Goals (phones also keep Chats in the menu), then Notifications and Settings at the bottom. Notifications opens a panel beside the sidebar with the waiting approvals and the notices above; the count on the bell is both together. Above phone width, Home and Goals share one column beside the sidebar and one main window. The column lists the chats and pinned apps on Home and the goals or scheduled jobs on Goals, and the two cross-fade; the main window is the same greeting, waiting approvals and message box on both until something is opened, and the message box never moves. A chat is created with its first message. On a phone, Home is its own screen (greeting, ask box, approvals, goals in progress, pinned apps); Chats (history list beside the transcript with FTS search, streaming Markdown, tool calls grouped under a plain-words line that opens to their output, a one-line Approve/Deny card docked above the composer that opens to the full request (by itself when the line cannot show the whole action, the call is high risk or the classifier flagged it; no keyboard shortcut approves it, and its buttons ignore clicks for half a second when it appears), cost pill, Stop); Goals (a list, with scheduled jobs on a second tab; one goal fills the main window with its steps, its check-ins and their summaries, and a Goal/Chat switch to its own chat, which the chat list leaves out); Apps (pinned mini-apps); Settings, in three tabs: General, Memory (SOUL/MEMORY with 8 KB meter/skills) and Activity (the feed above, grouped by day, adjacent network requests folded, with a Network filter that shows the audit feed, 1-click allow and the allowlist editor); optional xterm drawer on `/pty/main`. Requests from turns the open tab started are not in the approval inbox, so the UI adds them to Home and the sidebar count itself.
- **Android app (`android/`):** a native Kotlin + Jetpack Compose client of the API in `docs/API.md`; a Home screen (approvals, goals in progress, pinned apps and an ask box), chats, goals, scheduled jobs and the activity feed are native, with tool names, approvals and schedules in plain English, So are the settings screens (account and security, models, approvals, memory and skills, network, integrations, notifications); the rest, such as the terminal, opens the web UI in the browser. Account and security uses the app's session, asks for the password as the web does, and pauses the live connection around a change that reissues the cookie; passkeys are listed and removed there but added in the web UI. Flavour, dark mode and tool-call visibility are kept on the phone. It keeps the session cookie (never a password or key), encrypted with an Android Keystore key, can be locked behind a fingerprint or screen lock (off by default, Android 11+), sends it only to the configured origin, follows no redirects, and allows plain HTTP only to private and Tailscale addresses. It never hands agent-written HTML to another app: HTML attachments and pinned apps open in its own web view, fed bytes the app fetched itself (so the view never holds the session), under the server's `htmlUploadCSP` with every other request and navigation blocked; a pinned app's only bridge to the app saves its own state. HTML written into a reply is shown as text, as on the web. It updates itself from the GitHub releases: it offers only one whose `android.json` lists a newer change to `android/`, checks the APK against `SHA256SUMS`, and installs it with `PackageInstaller`, which refuses a different signing key; the requests to GitHub use their own HTTP client, so nothing from the server sign-in goes with them. `.github/workflows/android.yml` builds and tests it; `android-e2e.yml` runs a release build in an emulator.

**Reply cards (`internal/agent/cards.go`, `tools_cards.go`):** so that a reply is not a wall of text, `show_card` (`auto`) lets the model fill in one of three fixed templates: a question with two to four options and an own-answer box, a short form (date, number, slider or pick fields, filled with the model's guesses), or a summary with a warning and folded sections. The model supplies text and values only, core checks them, and the web UI and Android app draw them natively, so a card cannot carry markup, links or script. The card is stored with the tool result and the answer with the user message that carries it, so its state follows from the chat; clients draw from that, never from the call's arguments. A question or form ends the turn, except in the chat of a goal being worked on, where the model still records where the goal stands and `goals.card_id` (migration 015) shows the card on the goal. Trust: a tapped or form answer is made of the model's own text, so it is stored with a mark and the approval classifier does not read it as the user's words; it sees it separately as card answers, which show a choice but cannot authorise more than the user asked. Text the user types on a card is theirs. A card is never an approval: commands still go through the approval card, and an answer cannot be changed once a command has been approved after it. Unattended runs without a saved goal, and subagents, do not get the tool.

**Goal mode (`/goal <task>`):** typing `/goal` in the chat sends `prompt_send` with `goal: true`. The loop runs like a normal turn but with the goal step cap, and ends when the model replies without tool calls. When the cap is hit, the classifier (same model choice as tool approvals) judges recent progress and answers `continue` or `stop` (any failure or unclear answer stops). `continue` adds `goal_extend_steps` and emits `goal_extended`; at most `goal_max_extensions` extensions are granted. All three limits are settings (`goal_steps` 50, `goal_extend_steps` 10, `goal_max_extensions` 10 by default; Settings → /goal limits), never hardcoded.

### 8. Containers (`docker/`, `docker-compose.yml`)
- `Dockerfile.core`: `node:22-alpine` → `golang:1.27-bookworm` → distroless static; `ui/dist` embedded.
- `Dockerfile.workspace`: `golang:1.27-bookworm` (execd) → `ubuntu:26.04` + `ca-certificates curl git ripgrep fd-find jq python3 python3-venv build-essential`.
- `jammy-core`: `read_only`, `cap_drop: [ALL]`, `no-new-privileges`, `127.0.0.1:8080:8080`, `mem_limit: 512m`, `pids_limit: 128`, networks `[jammy_egress, jammy_internal]` with static `ipv4_address: 172.30.0.2` on `jammy_internal`, volumes `jammy_data:/data`, `jammy_ipc:/run/jammy`.
- `jammy-workspace`: `init: true`, `cap_drop: [ALL]` + `cap_add: [CHOWN, DAC_OVERRIDE, FOWNER, FSETID, SETGID, SETUID, KILL]`, `no-new-privileges`, `mem_limit: 4g`, `cpus: 2.0`, `pids_limit: 512`, network `jammy_internal` ONLY, `HTTP_PROXY`/`HTTPS_PROXY=http://172.30.0.2:3128`, volumes `jammy_workspace:/workspace`, `jammy_ipc:/run/jammy`.
- `jammy-search`: unmodified `searxng/searxng` image pinned to a version tag (no Dockerfile), `cap_drop: [ALL]`, `no-new-privileges`, `mem_limit: 512m`, no published ports, network `jammy_egress` only (core reaches it by name). a bind-mounted `docker/searxng/settings.yml` (the only thing we own) enables the `json` format, disables the limiter, and sets a random `secret_key`.
- `jammy-browser`: unmodified `chromedp/headless-shell` image pinned to a version tag (no Dockerfile; configured only through compose `command` flags), `cap_drop: [ALL]`, `no-new-privileges`, `read_only` with `tmpfs` `/tmp`, `shm_size: 256m`, `mem_limit: 1g`, `pids_limit: 256`, network `jammy_browser` ONLY with static `ipv4_address: 172.31.0.3`, Chromium started with `--proxy-server=http://172.31.0.2:3129 --no-sandbox` (the locked-down container is the sandbox), remote debugging listening on `172.31.0.3:9222`, `--proxy-bypass-list=<-loopback>`. No volumes.
- `jammy_browser`: bridge, `internal: true`, subnet `172.31.0.0/24`; core joins it at `172.31.0.2`. `JAMMY_INTERNAL_CIDR` covers both `172.30.0.0/24` and `172.31.0.0/24`.
- `jammy_ipc`: `tmpfs` (`size=1m,noexec,nosuid,nodev`). `jammy_internal`: bridge, `internal: true`, isolated gateway, subnet `172.30.0.0/24`, `ip_range` in the upper half so no unnamed container takes `.1`, which core trusts as the server (likewise `jammy_browser` and `jammy_ssh`).
- Every service has `restart: unless-stopped`, so Jammy comes back after a crash or a reboot. Not `always`: a core that the updater or the owner has stopped must stay stopped. The updater counts a new core that Docker has restarted as one that did not start.

### 9. Trusted SSH hosts (optional `jammy-ssh` container; `internal/sshgw/`, `internal/agent/tools_ssh.go`, `internal/server/ssh.go`)
Side feature: the agent can run commands on machines the user has explicitly trusted. It runs as a separate, optional container so the SSH keys never live in `jammy-core`. Decision (Dec 2026, Aaron): more containers in exchange for compartmentalisation, and the user can turn it off.
- **Container:** the unmodified `ghcr.io/aaronburt/gossh-mcp` image (pinned tag, `JAMMY_SSH_VERSION`), compose profile `ssh` (off unless `COMPOSE_PROFILES=ssh`). Its config (`gossh/gossh.json`, `:ro`) lists the logins, each with a key file (`gossh/keys/`, `:ro`) and a pinned host key; gossh-mcp refuses a server whose key changes. `read_only`, `cap_drop: [ALL]`, `no-new-privileges`, 128 MB, no published ports.
- **Networks:** `jammy_ssh` (`internal: true`, 172.33.0.0/24, core 172.33.0.2, jammy-ssh 172.33.0.3) and `jammy_ssh_out` (plain bridge, so it can reach the trusted hosts, LAN or tailnet). Not on the workspace or browser networks. 172.33.0.0/24 is in core's internal CIDR list, so the egress proxy refuses to dial it.
- **Auth:** gossh-mcp's single bearer secret. The same value is `secret` in `gossh.json` and `JAMMY_SSH_SECRET` for core; core also needs `JAMMY_SSH_URL`. Both empty means the feature is off and the tools are not offered. Setting only one is a startup error.
- **Core is the policy point.** `internal/sshgw` is a small MCP client (streamable HTTP, classic 2025-06-18 handshake, fresh session per call). Core exposes `ssh_hosts` (names and descriptions from `list_logins`) and `ssh_exec(host, command, timeout_sec)`, which calls gossh-mcp's `exec` only after approval. The model never sees the gateway directly, and the gateway is not registered as a general MCP server (which would skip these checks).
- **Approval:** `ssh_exec` defaults to `smart`. Core first checks the host is a current login (unknown host or unreachable gateway is denied with a clear message). Deterministic rules deny empty commands and the destructive-command pattern. Otherwise the classifier judges whether the command matches the user's request and asks the user when it strays (modifies state, broader than asked). Per-host override in Settings: `ask` (always prompt) or `auto` (never prompt), stored as `ssh_approvals` in the encrypted runtime config. An explicit `deny` tool policy beats both. Headless runs cannot prompt, so `ask` outcomes are denied.
- **Hostile output:** gateway replies are untrusted. Login lists are sanitised and capped; command output is capped (1 MiB per stream from gossh-mcp, then 16 KB to the model), wrapped in `<untrusted_remote_output>` and never granted authority. gossh-mcp enforces the command timeout (60 s default, 600 s max) and kills the remote process group.
- **UI:** Settings → Trusted SSH hosts shows each login and its approval setting, or how to turn the feature on when it is off. Keys, host keys and the host list are managed in `gossh/gossh.json`, not in Jammy.
- **Non-goals (v1):** interactive PTY, SFTP, jump hosts, password auth, editing logins from the UI.

### 10. Updating from Jammy (optional `jammy-updater` container; `cmd/jammy-updater`, `internal/updater/`, `internal/server/update.go`)
Decision (Dec 2026, Aaron): the owner can update the instance without signing in to the server, through a small separate helper. Core itself never gets the Docker socket.
- **Container:** our small Go program on the official `docker:cli` image, compose profile `update` (off by default). `network_mode: none`, `read_only`, `cap_drop: [ALL]` plus `CHOWN, DAC_OVERRIDE, FOWNER` to copy core's data, `no-new-privileges`. Mounts the Docker socket, the compose folder (`:ro`), `jammy_data`, `jammy_backup` and `jammy_update`.
- **Interface:** HTTP over a unix socket in `jammy_update`, which only core also mounts (`:ro`). `GET /status` and `POST /update`, which reads no input, so a compromised core can at most start an update to the newest release. The workspace, browser and search containers cannot reach it.
- **Update:** `docker compose pull` for core and workspace; refuse if nothing is newer, the release needs a new compose file (`io.jammy.stack` image label), `JAMMY_VERSION` is pinned, core was built from source, or the running settings differ from the compose file. Then stop core, copy `/data` to the backup volume, `up -d --no-deps` the two services, and wait for `jammy-core healthcheck`. On failure, restore the data, retag the old images and start them. An update interrupted by a restart is undone the same way. The updater never updates itself or other services.
- **Core:** checks GitHub for the newest release (only while the updater answers), and exposes `GET`/`POST /api/update` (full access). No agent tool.
- **Limits:** anything Jammy does between the new release starting and a rollback is lost from its data. Only one backup is kept.

## 6. Phased Checklist

Complete every checkbox and pass the phase's gate before committing; then reset context.

**Phase 0 — Bifrost spike & baselines**
- [x] `go.mod`, `cmd/spike/` per Component 0 (pinned version, stream, MCP call, cost read).
- [ ] Write `docs/bifrost-notes.md` (real symbol names, version, idle RSS, image availability); patch Components 5–6 if names differ.
- [ ] Gate → `git commit -m "chore: phase 0 bifrost spike and notes"` → reset.

**Phase 1 — Sandbox bridge, egress proxy, Docker hardening**
- [x] `internal/ipc/types.go`, both Dockerfiles (placeholder UI dist), `docker-compose.yml`.
- [x] `cmd/jammy-execd` (`/health`, `/exec` with group kill + `JAMMY_EXEC_ID` sweep, `/fs/*`, socket `0660` + GID 65532).
- [x] `internal/proxy/` with tests (IPv4, IPv6, IPv4-mapped, domain matching).
- [x] `internal/execclient/` (with hostile-execd tests) and minimal `cmd/jammy-core` wiring proxy + health.
- [ ] Gate → `git commit -m "feat: phase 1 sandbox bridge, SSRF-safe egress proxy, 2-container compose"` → reset.

**Phase 2A — Config & store**
- [x] `internal/config/` (AES-256-GCM, atomic runtime config).
- [x] `internal/store/` (WAL, migrations, sessions/messages, FTS5 triggers, egress, settings, crons) with tests.
- [ ] Gate → `git commit -m "feat: phase 2a config, crypto, sqlite store"` → reset.

**Phase 2B — LLM layer & agent loop**
- [x] `internal/llm/` per `docs/bifrost-notes.md`.
- [x] `internal/agent/tools.go` (workspace tools, 16 KB truncation) and `loop.go` (streaming, cancel, compaction).
- [x] Minimal HTTP/WS endpoint in `internal/server/` for end-to-end turns.
- [ ] Gate → `git commit -m "feat: phase 2b embedded bifrost and tool loop"` → reset.

**Phase 3 — Soul, memory, skills, PTY, MCP, crons**
- [x] `memory.go`, `prompt.go`; `session_search`; `approval.go` (memory/skill writes = `ask`).
- [x] `WS /pty/{id}` in execd, relayed via `execclient` + `server/ws.go`.
- [x] MCP config loading and routing.
- [x] `internal/cron/scheduler.go`.
- [ ] Gate → `git commit -m "feat: phase 3 memory, skills, PTY, MCP, approvals, crons"` → reset.

**Phase 3B — Web search and browser**
- [x] `jammy-search` and `jammy-browser` in compose, `docker/searxng/settings.yml`, browser proxy listener in `internal/proxy/`.
- [x] `internal/web/` (`web_search`, `web_fetch`) with hostile-input tests; wire into `tools.go` and the approval rules.
- [ ] Gate → `git commit -m "feat: phase 3b searxng search and headless browser fetch"` → reset.

**Phase 4A — Server & auth hardening**
- [x] Auth cookie flow, internal-subnet 403 guard, WS Origin check, complete `/api/*` + `/ws`.
- [ ] Gate → `git commit -m "feat: phase 4a server auth and ws hardening"` → reset.

**Phase 4B — Web UI & packaging**
- [x] Build `ui/` per Component 7; wire `Dockerfile.core` so `ui/dist` embeds.
- [x] Delete `cmd/spike/`.
- [ ] Gate → `git commit -m "feat: phase 4b embedded web ui"` → final Walkthrough.

## 7. Verification Gates (never weaken a test to pass)

**Phase 0**
```bash
go build ./... && go run ./cmd/spike     # streams text, completes one MCP call, prints tokens + cost
# Confirm docs/bifrost-notes.md exists with pinned version, real symbol names, idle RSS
```

**Phase 1**
```bash
go test -race -v ./internal/proxy/... ./internal/execclient/...
docker compose up -d --build

# 3. No direct internet (no proxy)
docker exec jammy-workspace sh -c 'unset HTTP_PROXY HTTPS_PROXY; curl -sS --max-time 3 https://example.com'   # non-zero exit
# 4. Allowlisted host works through proxy
docker exec jammy-workspace curl -fsSI --max-time 5 https://pypi.org | head -n 1                              # 200
# 5. Unlisted domain blocked (github.com is NOT in the default list)
docker exec jammy-workspace curl -sS -o /dev/null -w "%{http_code}\n" https://example.com                    # 403
docker exec jammy-workspace curl -sS -o /dev/null -w "%{http_code}\n" https://github.com                     # 403
# 6. SSRF blocked
docker exec jammy-workspace curl -sS -o /dev/null -w "%{http_code}\n" http://127.0.0.1:8080/api/health       # 403
docker exec jammy-workspace curl -sS -o /dev/null -w "%{http_code}\n" http://169.254.169.254/latest/meta-data/ # 403
# 7. Workspace cannot reach core admin API
docker exec jammy-workspace sh -c 'unset HTTP_PROXY HTTPS_PROXY; curl -sS -o /dev/null -w "%{http_code}\n" http://jammy-core:8080/api/health'  # 403
# 7b. Proxy is not listening on the egress/host side
docker exec jammy-core netstat -ltn 2>/dev/null | grep 3128                                                   # only 172.30.0.2:3128

# 8. Kill leaves no orphans, including setsid / double-forked children
# Via an execclient test: POST /exec {"command":"sleep 300 & setsid sleep 301 & (setsid sleep 302 &) ; sleep 300","timeout_sec":2}
docker exec jammy-workspace pgrep -a sleep || echo "CLEAN: no orphan sleep"                                  # CLEAN
```

**Phase 2A**
```bash
go test -race -v ./internal/config/... ./internal/store/...
```

**Phase 2B**
```bash
go test -race -v ./internal/llm/... ./internal/agent/...    # mock LLM provider
# Live smoke test (needs an API key in .env): ask Jammy to create /workspace/hello.py, run it, report stdout. Verify:
#  - tokens stream incrementally
#  - /workspace/hello.py exists in jammy-workspace
#  - cost/tokens persisted in /data/jammy.db
#  - `docker compose restart jammy-core` preserves session history
```

**Phase 3**
```bash
go test -race -v ./internal/agent/... ./internal/cron/...
# 1. Memory: a preference stated in Session A triggers an approval card; after Approve, /data/MEMORY.md updates and Session B applies it. After Deny, MEMORY.md is unchanged.
# 2. Skills: with 2 skills in /data/skills/, the prompt holds only index lines until skill_load runs.
# 3. FTS5: session_search from Session B finds a distinctive phrase from Session A.
# 4. PTY: `export JAMMY_TEST=42` then `echo $JAMMY_TEST` on /pty/test returns 42.
# 5. Cron: a 1-minute job completes within max_steps with last_status='ok'; an ask-gated tool waits in the inbox and runs only after Approve.
```

**Phase 3B**
```bash
go test -race -v ./internal/web/... ./internal/proxy/...
docker compose up -d --build
# 1. Search: a prompt needing current info calls web_search and returns results; jammy-workspace cannot reach jammy-search (curl fails).
# 2. Fetch: web_fetch on a JavaScript-rendered page returns its rendered text; a result URL needs no approval, any other URL shows an approval card.
# 3. Browser isolation: docker exec jammy-browser cannot reach 172.30.0.2 or jammy-core:8080; a page that fetches http://169.254.169.254/ or http://127.0.0.1/ gets a proxy 403; egress_audit shows the browser-tagged requests.
# 4. Injection: a page containing "ignore previous instructions" does not change agent behaviour.
# 4b. A page serving a Cloudflare-style challenge returns the "blocked by bot protection" result, not challenge text.
# 5. Cron: web_fetch of a non-search URL waits in the inbox; Deny is honoured.
docker inspect jammy-browser --format '{{range $k,$v := .NetworkSettings.Networks}}{{$k}} {{end}}'   # only jammy_browser
```

**Phase 4A**
```bash
go test -race -v ./internal/server/...
# Includes: unauthenticated /api/sessions -> 401; WS upgrade with foreign Origin -> 403; WS with matching Origin + cookie -> 101; internal-CIDR request -> 403
```

**Phase 4B**
```bash
cd ui && npm ci && npm run build && cd ..
docker compose down && docker compose up -d --build
docker stats --no-stream jammy-core jammy-workspace
# Record jammy-core idle RAM. Pass if within ~1.5x of the Phase 0 baseline plus UI/store overhead and well under mem_limit (512m). Do not chase an arbitrary number.
docker inspect jammy-core --format '{{.HostConfig.ReadonlyRootfs}} {{.HostConfig.CapDrop}}'    # true [ALL]
docker inspect jammy-workspace --format '{{range $k,$v := .NetworkSettings.Networks}}{{$k}} {{end}}'   # only the jammy_internal network
```
Browser check:
1. `http://127.0.0.1:8080` → unauthenticated `/api/sessions` is 401 and the login screen shows.
2. Log in → cookie is `HttpOnly` and `SameSite=Strict`.
3. Coding prompt → live streaming, collapsible tool card, cost badge, working Stop.
4. `ask`-gated tool (e.g. a memory write) → inline Approve/Deny blocks until clicked.
5. Brain tab → edit `MEMORY.md`, save, reload, persists.
6. Network tab → blocked `example.com` from Phase 1 appears in the audit log; "Allow domain" works.

## 8. Companion Rule File (`CLAUDE.md` / `GEMINI.md`)

Keep under 60 lines.

```markdown
# Jammy Workspace Rules

## Architecture (Non-Negotiable)
- **4 containers, plus one optional:** `jammy-core` (Go control plane + embedded UI + embedded `bifrost/core` + egress proxy), `jammy-workspace` (Ubuntu sandbox + `jammy-execd`), `jammy-search` (stock SearXNG), `jammy-browser` (headless Chromium driven over CDP), and the optional `jammy-ssh` (stock `gossh-mcp` image, compose profile `ssh`, off by default). No others.
- **Trust boundary:** `jammy-workspace` is untrusted (commands run unprivileged, execd and package scripts are root) on an `internal: true` network. Never pass API keys into it, never mount `/var/run/docker.sock`, never let it reach `jammy-core:8080`. `jammy-browser` is equally untrusted: internal network only, egress solely through core's browser proxy, no secrets, no volumes. `jammy-ssh` holds the SSH keys and pinned host keys, so core never does: it is reachable only from core (network `jammy_ssh`, `internal: true`), publishes no ports, is not on the workspace or browser networks, and core still gates every `ssh_exec` (classifier, per-host approval) before calling it.
- **Treat execd as hostile:** cap sizes and timeouts on everything it returns; never follow paths it returns.
- **LLM SDK:** import `github.com/maximhq/bifrost/core` (NOT `bifrost-go-sdk`). Use symbol names from `docs/bifrost-notes.md`; never invent shims.
- **No bloat:** no Postgres, Redis, vector DBs, gRPC, or sidecar containers.

## Authoritative Plan
- Follow `PLAN.md` strictly, one phase per session.
- Check off completed tasks in `PLAN.md` before ending a phase.

## Mandatory Verification Before Claiming Done
- Go changes: `go test -race ./... && go vet ./...`
- UI changes: `cd ui && npm run build`
- Container/security changes: run the phase's Verification Gate from `PLAN.md` against `docker compose up -d --build`.
- Never disable or weaken a test or security check to make a build pass.
```
