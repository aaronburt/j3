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
export type Policy = "auto" | "ask" | "deny";
export type Provider = { name: string; key: string; state: string };
export type Container = { name: string; role: string; mem: string };
export type Skill = { name: string; desc: string };

export type SessionJSON = {
  id: string;
  title: string;
  provider: string;
  model: string;
  updated_at: string;
};

export type MessageJSON = {
  id: number;
  role: string;
  text: string;
  payload: unknown;
  tool_call_id?: string;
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

export class ApiError extends Error {
  status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
  }
}

export async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    credentials: "same-origin",
    headers: body === undefined ? undefined : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (res.status === 401 && path !== "/api/auth/login") {
    window.dispatchEvent(new Event("jammy:unauthorized"));
  }
  if (!res.ok) {
    throw new ApiError(res.status, await errorMessage(res));
  }
  if (res.status === 204) {
    return undefined as T;
  }
  return (await res.json()) as T;
}

async function errorMessage(res: Response): Promise<string> {
  try {
    const data: unknown = await res.json();
    if (data && typeof data === "object" && "error" in data) {
      const message = (data as { error?: unknown }).error;
      if (typeof message === "string") return message;
    }
  } catch {
  }
  return res.statusText || `request failed (${res.status})`;
}

export async function login(token: string): Promise<void> {
  await request<void>("POST", "/api/auth/login", { token });
}

export async function logout(): Promise<void> {
  await request<void>("POST", "/api/auth/logout");
}

export async function me(): Promise<void> {
  await request<void>("GET", "/api/auth/me");
}

export async function listSessions(): Promise<SessionJSON[]> {
  return request<SessionJSON[]>("GET", "/api/sessions");
}

export async function createSession(): Promise<SessionJSON> {
  return request<SessionJSON>("POST", "/api/sessions");
}

export async function renameSession(id: string, title: string): Promise<SessionJSON> {
  return request<SessionJSON>("PATCH", `/api/sessions/${encodeURIComponent(id)}`, { title });
}

export async function deleteSession(id: string): Promise<void> {
  await request<void>("DELETE", `/api/sessions/${encodeURIComponent(id)}`);
}

export async function listMessages(id: string): Promise<MessageJSON[]> {
  return request<MessageJSON[]>("GET", `/api/sessions/${encodeURIComponent(id)}/messages`);
}

export async function search(q: string): Promise<SearchHitJSON[]> {
  return request<SearchHitJSON[]>("GET", `/api/search?q=${encodeURIComponent(q)}`);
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
