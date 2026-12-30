export type Page = "home" | "chat" | "sessions" | "apps" | "brain" | "network" | "goals" | "activity" | "settings";

export type Session = { id: string; title: string; meta: string; snippet: string; parentId?: string; goal?: boolean };

export type ToolKind = "search" | "fetch" | "shell";

export type SearchResult = { title: string; url: string; snippet: string };

export type AttachmentJSON = {
  name: string;
  path: string;
  content_type?: string;
};

export type MediaConfig = {
  vision?: string;
  ocr?: string;
  audio_in?: string;
  audio_in_mode?: "transcription" | "chat_audio" | "";
  audio_out?: string;
  audio_out_voice?: string;
};

/** One line of a form card. value is Jammy's guess, in the form an answer takes. */
export type CardField = {
  label: string;
  type: "date" | "number" | "slider" | "pick";
  value: string;
  min: number;
  max: number;
  step: number;
  unit?: string;
  choices?: string[];
};

/** Holds one of option (from 1), text the user typed, or a form's values in order. */
export type CardAnswer = { card: string; option?: number; text?: string; values?: string[] };

export type CardJSON = {
  id: string;
  kind: "question" | "form" | "summary";
  title: string;
  detail?: string;
  options?: { label: string; detail?: string }[];
  fields?: CardField[];
  warning?: string;
  sections?: { heading: string; text: string }[];
  /** Left out for a summary. chat: answered by a message. closed: replaced by a newer card. */
  state?: "open" | "answered" | "chat" | "closed";
  answer?: CardAnswer;
  can_change?: boolean;
};

export type ChatItem =
  // answer is set when this answered a card, which then shows it in place of a bubble.
  | { type: "user"; id?: number; at?: string; text: string; attachments?: AttachmentJSON[]; steering?: boolean; answer?: CardAnswer }
  | { type: "card"; id?: number; card: CardJSON }
  | { type: "assistant"; id?: number; at?: string; text: string; tokensIn?: number; tokensOut?: number; costUsd?: number }
  | {
      type: "tool";
      id?: number;
      kind: ToolKind;
      name: string;
      arg: string;
      summary: string;
      body: string[];
      results?: SearchResult[];
      attachments?: AttachmentJSON[];
      ok?: boolean;
    }
  | {
      type: "approval";
      tool: string;
      note: string;
      diff: string;
      reason?: string;
      /** The call runs a script that can be allowed until it is edited. */
      canAlways?: boolean;
      state: "pending" | "approved" | "denied" | "cancelled";
      toolCallId: string;
    };

export type AllowEntry = { domain: string; added_by: string };
export type AuditEntry = { id: number; method: string; domain: string; allowed: boolean; source: string; created_at: string };
export type Cron = { id: string; name: string; prompt: string; schedule: string; last: string; status: string; enabled: boolean };
export type CronJSON = {
  id: string;
  name: string;
  schedule: string;
  prompt: string;
  provider: string;
  model: string;
  max_steps: number;
  enabled: boolean;
  last_run_at: string | null;
  last_status: string;
  last_session_id: string;
  /** A one-off, which runs the next time its schedule matches and no more. */
  once?: boolean;
};

export type CronInput = {
  name: string;
  schedule: string;
  prompt: string;
  provider: string;
  model: string;
  max_steps: number;
  enabled: boolean;
};
export type Policy = "auto" | "smart" | "ask" | "deny";
export type Provider = { name: string; key: string; state: string };
export type Container = { name: string; role: string; mem: string };
export type Skill = { name: string; description: string };
export type SkillDetail = Skill & { body: string };
export type MemoryDoc = { content: string; cap: number };

export type SessionJSON = {
  id: string;
  title: string;
  provider: string;
  model: string;
  parent_id?: string;
  /** A goal's own chat, which is listed with the goal and not among the chats. */
  goal?: boolean;
  tokens_in: number;
  tokens_out: number;
  cost_usd: number;
  updated_at: string;
};

export type MessageJSON = {
  id: number;
  role: string;
  text: string;
  payload: unknown;
  tool_call_id?: string;
  card?: CardJSON;
  card_answer?: CardAnswer;
  tokens_in: number;
  tokens_out: number;
  cost_usd: number;
  created_at: string;
};

export type SearchHitJSON = {
  message_id: number;
  session_id: string;
  snippet: string;
};

export type ProviderPreset = { id: string; label: string; base_url?: string };

export type ProviderJSON = {
  name: string;
  configured: boolean;
  key_hint: string;
  base_url: string;
  models: string[];
};

export type SettingsJSON = {
  default_provider: string;
  default_model: string;
  fallbacks: string[];
  goal_steps: number;
  goal_extend_steps: number;
  goal_max_extensions: number;
  /** Minutes between heartbeats; 0 is off. */
  heartbeat_minutes: number;
  custom_introductions: boolean;
  reasoning_effort: string;
  /** Reasoning in goals' chats: highest, auto (as reasoning_effort) or a level. */
  goal_reasoning: string;
  compact_limit: number;
  media?: MediaConfig;
  classifier_model?: string;
  classifier_reasoning?: string;
  approvals: Record<string, Policy>;
  providers: ProviderJSON[];
};

export type SettingsUpdate = {
  default_provider?: string;
  default_model?: string;
  fallbacks?: string[];
  goal_steps?: number;
  goal_extend_steps?: number;
  goal_max_extensions?: number;
  heartbeat_minutes?: number;
  custom_introductions?: boolean;
  reasoning_effort?: string;
  goal_reasoning?: string;
  compact_limit?: number;
  media?: MediaConfig;
  classifier_model?: string;
  classifier_reasoning?: string;
  approvals?: Record<string, Policy>;
};

export type ContextInfoJSON = {
  context_limit: number;
  compact_limit: number;
};

/** A card on the first screen: a chat to go back to, a request for the message box, or a pinned app. */
export type Suggestion =
  | { kind: "chat"; title: string; why?: string; session_id: string }
  | { kind: "idea"; title: string; why?: string; prompt: string }
  | { kind: "app"; title: string; why?: string; app_id: string };

export type IntroJSON = {
  enabled: boolean;
  title?: string;
  highlight?: string;
  suggestions?: Suggestion[];
};

export type ProviderUpdate = {
  api_key?: string;
  base_url?: string;
  models?: string[];
};

export type WorkspaceHealth = {
  status: string;
  uptime_sec: number;
  disk_free_bytes: number;
};

export type StatusJSON = {
  core: string;
  workspace?: WorkspaceHealth;
  workspace_error?: string;
  search: string;
  browser: string;
};

export class ApiError extends Error {
  status: number;
  /** A password sign-in that also needs an authenticator or recovery code. */
  codeRequired: boolean;

  constructor(status: number, message: string, codeRequired = false) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.codeRequired = codeRequired;
  }
}

export async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    credentials: "same-origin",
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  // A refused sign-in is not a session ending.
  if (res.status === 401 && path !== "/api/auth/login" && path !== "/api/auth/passkey/login") {
    window.dispatchEvent(new Event("jammy:unauthorized"));
  }
  if (!res.ok) {
    const failure = await errorBody(res);
    throw new ApiError(res.status, failure.message, failure.codeRequired);
  }
  if (res.status === 204) {
    return undefined as T;
  }
  return (await res.json()) as T;
}

async function errorBody(res: Response): Promise<{ message: string; codeRequired: boolean }> {
  let codeRequired = false;
  try {
    const data: unknown = await res.json();
    if (data && typeof data === "object" && "error" in data) {
      const { error, code_required } = data as { error?: unknown; code_required?: unknown };
      codeRequired = code_required === true;
      if (typeof error === "string") return { message: error, codeRequired };
    }
  } catch {
  }
  return { message: res.statusText || `request failed (${res.status})`, codeRequired };
}

async function errorMessage(res: Response): Promise<string> {
  return (await errorBody(res)).message;
}

export async function login(token: string): Promise<void> {
  await request<void>("POST", "/api/auth/login", { token });
}

export async function passwordLogin(username: string, password: string, code: string): Promise<void> {
  await request<void>("POST", "/api/auth/login", { username, password, code });
}

export async function authMethods(): Promise<{ account: boolean; passkey: boolean }> {
  return request("GET", "/api/auth/methods");
}

export async function logout(): Promise<void> {
  await request<void>("POST", "/api/auth/logout");
}

export async function logoutAll(): Promise<void> {
  await request<void>("POST", "/api/auth/logout-all");
}

export async function me(): Promise<void> {
  await request<void>("GET", "/api/auth/me");
}

export async function listSessions(): Promise<SessionJSON[]> {
  return request<SessionJSON[]>("GET", "/api/sessions");
}

export async function createSession(model = ""): Promise<SessionJSON> {
  return request<SessionJSON>("POST", "/api/sessions", model ? { model } : undefined);
}

export type SessionUpdate = { title?: string; provider?: string; model?: string };

export async function renameSession(id: string, title: string): Promise<SessionJSON> {
  return request<SessionJSON>("PATCH", `/api/sessions/${encodeURIComponent(id)}`, { title });
}

export async function updateSession(id: string, patch: SessionUpdate): Promise<SessionJSON> {
  return request<SessionJSON>("PATCH", `/api/sessions/${encodeURIComponent(id)}`, patch);
}

export async function deleteSession(id: string): Promise<void> {
  await request<void>("DELETE", `/api/sessions/${encodeURIComponent(id)}`);
}

export async function listMessages(id: string): Promise<MessageJSON[]> {
  return request<MessageJSON[]>("GET", `/api/sessions/${encodeURIComponent(id)}/messages`);
}

export async function deleteMessage(sessionId: string, messageId: number): Promise<void> {
  await request<void>("DELETE", `/api/sessions/${encodeURIComponent(sessionId)}/messages/${messageId}`);
}

export async function search(q: string): Promise<SearchHitJSON[]> {
  return request<SearchHitJSON[]>("GET", `/api/search?q=${encodeURIComponent(q)}`);
}

/** zone is the one in use: the user's choice, else the one the browser reported. */
export type TimeZoneJSON = { zone: string; choice: string; detected: string };

export async function getTimeZone(): Promise<TimeZoneJSON> {
  return request<TimeZoneJSON>("GET", "/api/timezone");
}

export async function putTimeZone(body: { choice?: string; detected?: string }): Promise<TimeZoneJSON> {
  return request<TimeZoneJSON>("PUT", "/api/timezone", body);
}

export async function getSettings(): Promise<SettingsJSON> {
  return request<SettingsJSON>("GET", "/api/settings");
}

export async function getIntro(): Promise<IntroJSON> {
  return request<IntroJSON>("GET", "/api/intro");
}

/** Has other suggestions written now. */
export async function refreshIntro(): Promise<IntroJSON> {
  return request<IntroJSON>("POST", "/api/intro");
}

export async function getContextInfo(provider: string, model: string): Promise<ContextInfoJSON> {
  return request<ContextInfoJSON>("GET", `/api/context?provider=${encodeURIComponent(provider)}&model=${encodeURIComponent(model)}`);
}

export async function listProviderPresets(): Promise<ProviderPreset[]> {
  return request<ProviderPreset[]>("GET", "/api/provider-presets");
}

export async function putSettings(partial: SettingsUpdate): Promise<SettingsJSON> {
  return request<SettingsJSON>("PUT", "/api/settings", partial);
}

export async function putProvider(name: string, body: ProviderUpdate): Promise<SettingsJSON> {
  return request<SettingsJSON>("PUT", `/api/providers/${encodeURIComponent(name)}`, body);
}

export async function deleteProvider(name: string): Promise<SettingsJSON> {
  return request<SettingsJSON>("DELETE", `/api/providers/${encodeURIComponent(name)}`);
}

export async function getStatus(): Promise<StatusJSON> {
  return request<StatusJSON>("GET", "/api/status");
}

export async function listAllow(): Promise<AllowEntry[]> {
  return request<AllowEntry[]>("GET", "/api/egress/allowlist");
}

export async function addAllow(domain: string): Promise<AllowEntry> {
  return request<AllowEntry>("POST", "/api/egress/allowlist", { domain });
}

export async function removeAllow(domain: string): Promise<void> {
  await request<void>("DELETE", `/api/egress/allowlist/${encodeURIComponent(domain)}`);
}

export async function listAudit(limit = 100): Promise<AuditEntry[]> {
  return request<AuditEntry[]>("GET", `/api/egress/audit?limit=${limit}`);
}

export type ActivityKind = "all" | "actions" | "scheduled" | "problems" | "network";

export type ActivityStatus = "ok" | "failed" | "denied" | "cancelled" | "pending" | "started" | "allowed" | "blocked";

export type ActivityEntry = {
  id: string;
  type: "tool" | "run" | "network";
  created_at: string;
  session_id?: string;
  session?: string;
  scheduled?: boolean;
  chat_deleted?: boolean;
  tool?: string;
  summary: string;
  arguments?: string;
  result?: string;
  status: ActivityStatus;
  source?: string;
};

export type ActivityStats = {
  actions: number;
  problems: number;
  scheduled_runs: number;
  blocked: number;
  cost_usd: number;
};

export type ActivityPage = { entries: ActivityEntry[]; next?: string; last_24h?: ActivityStats };

export async function listActivity(kind: ActivityKind, before = ""): Promise<ActivityPage> {
  const query = new URLSearchParams({ kind });
  if (before) query.set("before", before);
  return request<ActivityPage>("GET", `/api/activity?${query}`);
}

export type UploadJSON = {
  name: string;
  path: string;
  size: number;
  content_type?: string;
};

export async function uploadFile(file: File): Promise<UploadJSON> {
  const form = new FormData();
  form.append("file", file, file.name);
  const res = await fetch("/api/uploads", {
    method: "POST",
    credentials: "same-origin",
    body: form,
  });
  if (res.status === 401) {
    window.dispatchEvent(new Event("jammy:unauthorized"));
  }
  if (!res.ok) {
    throw new ApiError(res.status, await errorMessage(res));
  }
  return (await res.json()) as UploadJSON;
}

export async function getSoul(): Promise<{ content: string }> {
  return request<{ content: string }>("GET", "/api/soul");
}

export async function updateSoul(content: string): Promise<void> {
  await request<void>("PUT", "/api/soul", { content });
}

export async function getHeartbeat(): Promise<{ content: string }> {
  return request<{ content: string }>("GET", "/api/heartbeat");
}

export async function updateHeartbeat(content: string): Promise<void> {
  await request<void>("PUT", "/api/heartbeat", { content });
}

export async function getMemory(): Promise<MemoryDoc> {
  return request<MemoryDoc>("GET", "/api/memory");
}

export async function updateMemory(content: string): Promise<void> {
  await request<void>("PUT", "/api/memory", { content });
}

export async function listSkills(): Promise<Skill[]> {
  return request<Skill[]>("GET", "/api/skills");
}

export async function getSkill(name: string): Promise<SkillDetail> {
  return request<SkillDetail>("GET", `/api/skills/${encodeURIComponent(name)}`);
}

export async function updateSkill(name: string, description: string, body: string): Promise<void> {
  await request<void>("PUT", `/api/skills/${encodeURIComponent(name)}`, { description, body });
}

export async function deleteSkill(name: string): Promise<void> {
  await request<void>("DELETE", `/api/skills/${encodeURIComponent(name)}`);
}

export async function listCrons(): Promise<CronJSON[]> {
  return request<CronJSON[]>("GET", "/api/crons");
}

export async function createCron(input: CronInput): Promise<CronJSON> {
  return request<CronJSON>("POST", "/api/crons", input);
}

export async function updateCron(id: string, input: CronInput): Promise<CronJSON> {
  return request<CronJSON>("PUT", `/api/crons/${encodeURIComponent(id)}`, input);
}

export async function deleteCron(id: string): Promise<void> {
  await request<void>("DELETE", `/api/crons/${encodeURIComponent(id)}`);
}

export async function runCron(id: string): Promise<void> {
  await request<{ status: string }>("POST", `/api/crons/${encodeURIComponent(id)}/run`);
}

export type AppJSON = {
  id: string;
  name: string;
  rev: number;
  /** Simple enough to be used on its card. */
  card: boolean;
  updated_at: string;
  schedule: string;
  instructions: string;
  cron_id: string;
  paused: boolean;
  last_run_at: string | null;
  last_status: string;
};

export async function listApps(): Promise<AppJSON[]> {
  return request<AppJSON[]>("GET", "/api/apps");
}

export async function pinApp(name: string, path: string): Promise<AppJSON> {
  return request<AppJSON>("POST", "/api/apps", { name, path });
}

export async function deleteApp(id: string): Promise<void> {
  await request<void>("DELETE", `/api/apps/${encodeURIComponent(id)}`);
}

/** `base` is the revision of the data the page last saw; a newer one on the server refuses the save. Returns the new revision. */
export async function saveAppState(id: string, state: unknown, base?: number): Promise<number> {
  const saved = await request<{ state_rev: number }>("PUT", `/api/apps/${encodeURIComponent(id)}/state`, { state, base });
  return saved.state_rev;
}

export async function setAppSchedule(id: string, schedule: string, instructions: string): Promise<AppJSON> {
  return request<AppJSON>("PUT", `/api/apps/${encodeURIComponent(id)}/schedule`, { schedule, instructions });
}

export function appPageURL(id: string, rev: number): string {
  return `/api/apps/${encodeURIComponent(id)}/page?rev=${rev}`;
}

export function uploadPreviewURL(filePath: string): string | null {
  const prefix = "/workspace/uploads/";
  if (!filePath.startsWith(prefix)) return null;
  const stored = filePath.slice(prefix.length);
  if (!stored || stored.includes("/") || stored.includes("\\") || stored.includes("..")) return null;
  return `/api/uploads/${encodeURIComponent(stored)}`;
}

export function isImageAttachment(att: AttachmentJSON): boolean {
  const ct = (att.content_type ?? "").toLowerCase();
  if (ct === "image/png" || ct === "image/jpeg" || ct === "image/webp" || ct === "image/gif") return true;
  return /\.(png|jpe?g|webp|gif)$/i.test(att.path);
}

export function isHTMLAttachment(att: AttachmentJSON): boolean {
  const ct = (att.content_type ?? "").toLowerCase();
  if (ct === "text/html") return true;
  return /\.html?$/i.test(att.path);
}

export function isAudioAttachment(att: AttachmentJSON): boolean {
  const ct = (att.content_type ?? "").toLowerCase();
  if (ct.startsWith("audio/")) return true;
  return /\.(mp3|wav|ogg|m4a|mp4|webm|flac)$/i.test(att.path);
}

export function isPDFAttachment(att: AttachmentJSON): boolean {
  const ct = (att.content_type ?? "").toLowerCase();
  if (ct === "application/pdf") return true;
  return /\.pdf$/i.test(att.path);
}

export async function synthesizeSpeechResponse(text: string, voice?: string): Promise<Response> {
  const res = await fetch("/api/speech", {
    method: "POST",
    credentials: "same-origin",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ text, voice: voice || undefined }),
  });
  if (res.status === 401) {
    window.dispatchEvent(new Event("jammy:unauthorized"));
  }
  if (!res.ok) {
    throw new ApiError(res.status, await errorMessage(res));
  }
  return res;
}

export async function synthesizeSpeech(text: string, voice?: string): Promise<Blob> {
  const res = await synthesizeSpeechResponse(text, voice);
  return await res.blob();
}

export type ProviderModelJSON = {
  id: string;
  name?: string;
  context_length?: number;
  max_output_tokens?: number;
  owned_by?: string;
  deprecated?: boolean;
  shutdown_date?: string;
  input_modalities?: string[];
  output_modalities?: string[];
  supports_reasoning?: boolean;
  reasoning_efforts?: string[];
  in_usd_per_mtok?: number;
  out_usd_per_mtok?: number;
};

export async function listProviderModels(provider: string, refresh = false): Promise<ProviderModelJSON[]> {
  const query = refresh ? "?refresh=1" : "";
  const data = await request<{ provider: string; models: ProviderModelJSON[] }>(
    "GET",
    `/api/providers/${encodeURIComponent(provider)}/models${query}`,
  );
  return data.models ?? [];
}

export type MCPServerJSON = {
  name: string;
  url: string;
  headers?: Record<string, string>;
};

export type MCPStatusJSON = {
  name: string;
  state: string;
  last_failure?: string;
  tool_count: number;
  resource_count: number;
  prompt_count: number;
};

export type MCPTestResultJSON = {
  ok: boolean;
  tool_count: number;
  resource_count: number;
  tools?: string[];
  error?: string;
};

export async function listMCPServers(): Promise<MCPServerJSON[]> {
  const data = await request<{ servers: MCPServerJSON[] }>("GET", "/api/mcp");
  return data.servers ?? [];
}

export async function getMCPStatus(): Promise<MCPStatusJSON[]> {
  const data = await request<{ servers: MCPStatusJSON[] }>("GET", "/api/mcp/status");
  return data.servers ?? [];
}

export async function putMCPServers(servers: MCPServerJSON[]): Promise<MCPServerJSON[]> {
  const data = await request<{ servers: MCPServerJSON[] }>("PUT", "/api/mcp", { servers });
  return data.servers ?? [];
}

export async function testMCPServer(server: MCPServerJSON): Promise<MCPTestResultJSON> {
  return request<MCPTestResultJSON>("POST", "/api/mcp/test", server);
}

export async function refreshMCPServer(name: string): Promise<{ name: string; tool_count: number }> {
  return request<{ name: string; tool_count: number }>("POST", `/api/mcp/${encodeURIComponent(name)}/refresh`);
}

export async function reconnectMCPServer(name: string): Promise<void> {
  await request<{ name: string; status: string }>("POST", `/api/mcp/${encodeURIComponent(name)}/reconnect`);
}


export type SSHApproval = "" | "ask" | "auto";

export type SSHHostJSON = {
  name: string;
  description?: string;
  approval?: SSHApproval;
};

export type SSHStatusJSON = {
  /** False when the jammy-ssh container is not configured. */
  enabled: boolean;
  hosts: SSHHostJSON[];
  error?: string;
};

export async function getSSHHosts(): Promise<SSHStatusJSON> {
  const data = await request<SSHStatusJSON>("GET", "/api/ssh/hosts");
  return { enabled: !!data.enabled, hosts: data.hosts ?? [], error: data.error };
}

export async function putSSHApprovals(approvals: Record<string, SSHApproval>): Promise<void> {
  await request<{ approvals: Record<string, string> }>("PUT", "/api/ssh/approvals", { approvals });
}

export type SecretJSON = { name: string; hint: string; hosts: string[] };

export async function getSecrets(): Promise<SecretJSON[]> {
  const data = await request<{ secrets: SecretJSON[] | null }>("GET", "/api/secrets");
  return data.secrets ?? [];
}

/** Values are write-only: no call returns one. Omit `value` to change only the hosts. */
export async function putSecret(name: string, hosts: string[], value?: string): Promise<SecretJSON[]> {
  const data = await request<{ secrets: SecretJSON[] | null }>("PUT", `/api/secrets/${encodeURIComponent(name)}`, { hosts, ...(value === undefined ? {} : { value }) });
  return data.secrets ?? [];
}

export async function deleteSecret(name: string): Promise<SecretJSON[]> {
  const data = await request<{ secrets: SecretJSON[] | null }>("DELETE", `/api/secrets/${encodeURIComponent(name)}`);
  return data.secrets ?? [];
}

export type ApprovalJSON = {
  id: string;
  session_id: string;
  title: string;
  tool: string;
  preview: string;
  reason?: string;
  can_always?: boolean;
  created_at: string;
};

export async function listApprovals(): Promise<ApprovalJSON[]> {
  return request<ApprovalJSON[]>("GET", "/api/approvals");
}

export async function replyApproval(id: string, approve: boolean, always?: boolean): Promise<void> {
  await request<void>("POST", `/api/approvals/${encodeURIComponent(id)}`, { approve, always });
}

/** A script the owner chose to always allow. Editing it drops the match. */
export type AllowedScriptJSON = { hash: string; label: string; added_at: string };

export async function listAllowedScripts(): Promise<AllowedScriptJSON[]> {
  return request<AllowedScriptJSON[]>("GET", "/api/allowed-scripts");
}

export async function deleteAllowedScript(hash: string): Promise<void> {
  await request<void>("DELETE", `/api/allowed-scripts/${encodeURIComponent(hash)}`);
}

/** News for the bell, kept until it is dismissed. Approvals are listed apart. */
export type NoticeJSON = {
  id: number;
  kind: string;
  title: string;
  question?: string;
  session_id: string;
  created_at: string;
};

export async function listNotices(): Promise<NoticeJSON[]> {
  return request<NoticeJSON[]>("GET", "/api/notices");
}

export async function dismissNotice(id: number): Promise<void> {
  await request<void>("DELETE", `/api/notices/${id}`);
}

/** Dismisses every notice up to this id, so one that just arrived stays. */
export async function dismissNotices(upTo: number): Promise<void> {
  await request<void>("DELETE", `/api/notices?up_to=${upTo}`);
}

export type NotificationsJSON = { url: string; has_token: boolean; public_url: string };

export async function getNotifications(): Promise<NotificationsJSON> {
  return request<NotificationsJSON>("GET", "/api/notifications");
}

export async function putNotifications(body: { url: string; token?: string; public_url: string }): Promise<NotificationsJSON> {
  return request<NotificationsJSON>("PUT", "/api/notifications", body);
}

export async function testNotification(): Promise<void> {
  await request<void>("POST", "/api/notifications/test");
}

export type GoalStep = {
  text: string;
  done: boolean;
  /** What showed Jammy that a ticked step is finished. */
  proof?: string;
  /** Who or what held an open step up at the last look, and why. */
  waiting_on?: "user" | "date" | "other";
  blocked?: string;
};

export type GoalStatus = "active" | "paused" | "done";

export type GoalNoteJSON = {
  id: number;
  note: string;
  /** What the check-in did and now understands, on the entry that ended it. */
  summary: string;
  /** The plan steps finished with this entry. */
  steps: string[];
  /** The same for every entry of one check-in; null outside one. */
  checkin_at: string | null;
  created_at: string;
};

export type GoalJSON = {
  id: string;
  title: string;
  objective: string;
  /** How check-ins should work; kept off the goal's card. */
  instructions: string;
  plan: GoalStep[];
  schedule: string;
  status: GoalStatus;
  /** What the last check-in needs from the user. */
  question: string;
  /** The card that asks question, if there is one. */
  card?: CardJSON;
  /** A date (YYYY-MM-DD), "none", or empty while nobody has said. */
  deadline: string;
  /** Where the date comes from, in a few words. */
  deadline_why: string;
  /** Jammy's best answer so far, in one line, and what it rests on. */
  answer: string;
  answer_detail: string;
  answered_at: string | null;
  session_id: string;
  next_check_at: string | null;
  /** When the heartbeat may carry on with the open steps, if it will. */
  resume_at: string | null;
  last_check_at: string | null;
  last_check_status: string;
  notes: GoalNoteJSON[];
};

export type GoalInput = { title?: string; objective?: string; instructions?: string; plan?: GoalStep[]; schedule?: string; status?: GoalStatus; deadline?: string };

export async function listGoals(): Promise<GoalJSON[]> {
  return request<GoalJSON[]>("GET", "/api/goals");
}

export async function createGoal(input: GoalInput): Promise<GoalJSON> {
  return request<GoalJSON>("POST", "/api/goals", input);
}

export async function updateGoal(id: string, input: GoalInput): Promise<GoalJSON> {
  return request<GoalJSON>("PUT", `/api/goals/${encodeURIComponent(id)}`, input);
}

export async function deleteGoal(id: string): Promise<void> {
  await request<void>("DELETE", `/api/goals/${encodeURIComponent(id)}`);
}

export async function checkGoal(id: string): Promise<void> {
  await request<{ status: string }>("POST", `/api/goals/${encodeURIComponent(id)}/check`);
}

/** The updater's progress. phase is "idle" once result says how it ended. */
export type UpdateStatusJSON = {
  phase: "idle" | "preparing" | "pulling" | "backing_up" | "restarting" | "checking" | "rolling_back";
  result?: "updated" | "up_to_date" | "refused" | "rolled_back" | "failed";
  message?: string;
  from?: string;
  to?: string;
  started_at?: number;
  finished_at?: number;
};

export type UpdateJSON = {
  current: string;
  /** Whether the optional updater runs. The fields below are only sent then. */
  enabled: boolean;
  latest?: string;
  newer?: boolean;
  busy?: number;
  status?: UpdateStatusJSON;
};

export async function getUpdate(refresh = false): Promise<UpdateJSON> {
  return request<UpdateJSON>("GET", refresh ? "/api/update?refresh=1" : "/api/update");
}

export async function postUpdate(force: boolean): Promise<UpdateStatusJSON> {
  return request<UpdateStatusJSON>("POST", "/api/update", { force });
}
