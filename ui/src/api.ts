export type Page = "chat" | "sessions" | "brain" | "network" | "crons" | "settings";

export type Session = { id: string; title: string; meta: string; snippet: string };

export type ToolKind = "search" | "fetch" | "shell";

export type ChatItem =
  | { type: "user"; text: string }
  | { type: "assistant"; text: string }
  | { type: "tool"; kind: ToolKind; name: string; arg: string; summary: string; body: string[]; ok?: boolean }
  | { type: "approval"; tool: string; note: string; diff: string; state: "pending" | "approved" | "denied" };

export type AllowEntry = { domain: string; by: "system" | "you" };
export type AuditEntry = { method: string; domain: string; ok: boolean; when: string };
export type Cron = { id: string; name: string; prompt: string; schedule: string; last: string; status: string; enabled: boolean };
export type Policy = "auto" | "ask" | "deny";
export type Provider = { name: string; key: string; state: string };
export type Container = { name: string; role: string; mem: string };
export type Skill = { name: string; desc: string };

export type Snapshot = {
  user: string;
  sessions: Session[];
  chats: Record<string, ChatItem[]>;
  soul: string;
  memory: string;
  skills: Skill[];
  allow: AllowEntry[];
  audit: AuditEntry[];
  crons: Cron[];
  policies: Record<string, Policy>;
  providers: Provider[];
  fallback: string;
  containers: Container[];
  model: string;
  cost: string;
  tokens: string;
  context: number;
};

const delay = (ms: number) => new Promise((r) => setTimeout(r, ms));

const seed: Snapshot = {
  user: "Aaron",
  sessions: [
    { id: "s1", title: "Go 1.27 HTTP demo", meta: "now · opencode-go", snippet: "Demo serves /items/{id} using only net/http" },
    { id: "s2", title: "[cron] Morning briefing", meta: "today 08:00 · ok", snippet: "Overnight changes in the repo and open issues" },
    { id: "s3", title: "Compose hardening review", meta: "yesterday · 42 msgs", snippet: "cap_drop ALL and read_only rootfs on jammy-core" },
    { id: "s4", title: "Why is apt blocked?", meta: "Mon · 9 msgs", snippet: "archive.ubuntu.com must be on the egress allowlist" },
    { id: "s5", title: "Draft release notes", meta: "Sun · 17 msgs", snippet: "Group merged PRs into user-facing changes" },
  ],
  chats: {
    s1: [
      { type: "user", text: "Find out what changed in Go 1.27 for the HTTP server, write a small demo, run it, and remember that I prefer standard library only." },
      { type: "assistant", text: "I'll look up the release notes first, then build and run a demo in the workspace." },
      {
        type: "tool",
        kind: "search",
        name: "web_search",
        arg: "go 1.27 net/http release notes",
        summary: "via jammy-search · 6 results · 1.4s",
        body: [
          "Go 1.27 Release Notes|go.dev/doc/go1.27|Changes to the language, toolchain and standard library, including net/http.",
          "net/http: new ServeMux options|github.com/golang/go/issues/71123|Proposal and discussion for connection-level idle timers on Server.",
          "What is new in Go 1.27|tip.golang.org/doc/go1.27|A walk through the headline features with short examples.",
        ],
      },
      {
        type: "tool",
        kind: "fetch",
        name: "web_fetch",
        arg: "go.dev/doc/go1.27",
        summary: "headless browser · 200 · 41 KB → 3.1k tokens",
        body: [
          "Go 1.27 Release Notes. Changes to the standard library: net/http — Server now exposes per-connection idle timers through ServeMux options; the new Request.PathValues helper returns all wildcard matches at once…",
          "fetched through core proxy · host allowlisted: go.dev",
        ],
      },
      {
        type: "tool",
        kind: "shell",
        name: "shell_exec",
        arg: "go run ./demo",
        summary: "exit 0 · 2.3s",
        ok: true,
        body: [
          "$ cd /workspace/demo && go run .",
          "listening on :9090",
          "GET /items/42 → 200 {\"id\":\"42\"}",
          "GET /items/ → 404",
          "… output truncated to 16 KB · full log /tmp/jammy-outputs/a91f.log",
        ],
      },
      { type: "assistant", text: "The demo serves /items/{id} using only net/http and answers correctly. I'd like to save your standard-library preference to memory." },
      {
        type: "approval",
        tool: "memory_append",
        note: "writes to MEMORY.md · injected into every future prompt",
        diff: "+ - Prefers Go standard library only; avoid third-party HTTP routers.",
        state: "pending",
      },
    ],
    s2: [
      { type: "user", text: "[cron] Summarise overnight changes in the repo and open issues." },
      { type: "assistant", text: "Three PRs merged overnight and two issues were opened. Nothing is blocking." },
    ],
    s3: [
      { type: "user", text: "Review the compose file for hardening gaps." },
      { type: "assistant", text: "jammy-core drops all capabilities and uses a read-only root filesystem. jammy-browser still needs a pids limit." },
    ],
    s4: [
      { type: "user", text: "Why does apt-get update hang in the workspace?" },
      { type: "assistant", text: "archive.ubuntu.com is not on the egress allowlist, so the proxy answers 403." },
    ],
    s5: [
      { type: "user", text: "Draft release notes from the merged PRs." },
      { type: "assistant", text: "Here is a draft grouped by user-facing change." },
    ],
  },
  soul: "You are Jammy, a calm and capable assistant that works inside a sandbox.\nPrefer small, verified steps. Explain what you ran and what happened.\nAsk before writing anything that you will remember forever.",
  memory: "# Memory\n- Aaron works in Go; keep dependencies minimal.\n- Deploys go through docker compose on a VPS behind Tailscale.\n- Prefers short answers with the command that was run.\n- Timezone: Europe/London.",
  skills: [
    { name: "release-notes", desc: "Turn merged PRs into user-facing release notes." },
    { name: "compose-debug", desc: "Inspect networks, healthchecks and logs for the 4-container stack." },
    { name: "go-test-loop", desc: "Run only failing tests while fixing, then the full suite once." },
  ],
  allow: [
    { domain: "archive.ubuntu.com", by: "system" },
    { domain: "pypi.org", by: "system" },
    { domain: "files.pythonhosted.org", by: "system" },
    { domain: "registry.npmjs.org", by: "system" },
    { domain: "proxy.golang.org", by: "system" },
    { domain: "go.dev", by: "you" },
  ],
  audit: [
    { method: "CONNECT", domain: "example.com", ok: false, when: "2 min ago" },
    { method: "CONNECT", domain: "proxy.golang.org", ok: true, when: "4 min ago" },
    { method: "CONNECT", domain: "github.com", ok: false, when: "9 min ago" },
    { method: "GET", domain: "archive.ubuntu.com", ok: true, when: "12 min ago" },
    { method: "CONNECT", domain: "pypi.org", ok: true, when: "31 min ago" },
  ],
  crons: [
    { id: "c1", name: "Morning briefing", prompt: "Summarise overnight changes in the repo and open issues.", schedule: "0 8 * * *", last: "today 08:00", status: "ok", enabled: true },
    { id: "c2", name: "Dependency check", prompt: "Run go list -u -m all and report anything stale.", schedule: "0 9 * * 1", last: "Mon 09:00", status: "ok", enabled: true },
    { id: "c3", name: "Memory tidy", prompt: "Consolidate MEMORY.md under 6 KB.", schedule: "0 3 * * 0", last: "Sun 03:00", status: "1 tool denied", enabled: false },
  ],
  policies: { shell_exec: "auto", file_write: "auto", memory_append: "ask", memory_replace: "ask", skill_save: "ask", web_fetch: "auto" },
  providers: [
    { name: "OpenCode Go", key: "sk-oc-••••••••3f9a", state: "primary" },
    { name: "Anthropic", key: "sk-ant-••••••••c21d", state: "fallback" },
    { name: "OpenAI", key: "not set", state: "off" },
    { name: "Custom (OpenAI-compatible)", key: "http://ollama:11434/v1", state: "fallback" },
  ],
  fallback: "opencode-go/glm-5.1 → anthropic/sonnet → openai/gpt",
  containers: [
    { name: "jammy-core", role: "UI, agent loop, proxy, SQLite", mem: "71 MB / 512 MB" },
    { name: "jammy-workspace", role: "Sandbox, no internet, no keys", mem: "240 MB / 4 GB" },
    { name: "jammy-search", role: "SearXNG metasearch", mem: "110 MB" },
    { name: "jammy-browser", role: "Headless Chromium via core proxy", mem: "180 MB" },
  ],
  model: "opencode-go / glm-5.1",
  cost: "$0.0412",
  tokens: "18.2k tokens",
  context: 14,
};

export const api = {
  async load(): Promise<Snapshot> {
    await delay(150);
    return structuredClone(seed);
  },

  async streamReply(prompt: string, onToken: (t: string) => void, signal: AbortSignal): Promise<void> {
    const words = `You asked: "${prompt}". The backend is not connected yet, so this is a mock reply streamed token by token.`.split(" ");
    for (const w of words) {
      if (signal.aborted) return;
      await delay(60);
      onToken(w + " ");
    }
  },
};
