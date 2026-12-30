import type { AttachmentJSON, CardAnswer, CardJSON } from "./api";

type EventFields = {
  session_id?: string;
  text?: string;
  reason?: string;
  can_always?: boolean;
  tool_call_id?: string;
  id?: string;
  data?: string;
  name?: string;
  arguments?: string;
  tokens_in?: number;
  tokens_out?: number;
  cost_usd?: number;
  card?: CardJSON;
  card_answer?: CardAnswer;
};

export type ServerEvent =
  | (EventFields & { type: "token_delta" })
  | (EventFields & { type: "tool_start" })
  | (EventFields & { type: "tool_output" })
  | (EventFields & { type: "tool_end" })
  | (EventFields & { type: "cost_update" })
  | (EventFields & { type: "turn_started" })
  | (EventFields & { type: "user_message" })
  | (EventFields & { type: "turn_done" })
  | (EventFields & { type: "steer_applied" })
  | (EventFields & { type: "goal_extended" })
  | (EventFields & { type: "error" })
  | (EventFields & { type: "session_updated" })
  | (EventFields & { type: "messages_deleted" })
  | (EventFields & { type: "egress_blocked" })
  | (EventFields & { type: "approval_required" })
  | (EventFields & { type: "approval_resolved" })
  | (EventFields & { type: "approvals_changed" })
  | (EventFields & { type: "notices_changed" })
  | (EventFields & { type: "cron_completed" })
  | (EventFields & { type: "apps_changed" })
  | (EventFields & { type: "goal_checkin" })
  | (EventFields & { type: "pty_output" })
  | (EventFields & { type: "pty_exit" });

export type ClientMessage =
  | { type: "prompt_send"; session_id: string; prompt: string; goal?: boolean; attachments?: AttachmentJSON[] }
  | { type: "card_answer"; session_id: string; answer: CardAnswer; change: boolean }
  | { type: "turn_cancel"; session_id?: string }
  | { type: "session_watch"; session_id: string }
  | { type: "approval_reply"; tool_call_id: string; approve: boolean; always?: boolean }
  | { type: "pty_attach"; id: string }
  | { type: "pty_input"; id: string; data: string }
  | { type: "pty_resize"; id: string; cols: number; rows: number }
  | { type: "pty_detach"; id: string };

export type SocketStatus = "open" | "closed";

const eventTypes = new Set<string>([
  "token_delta",
  "tool_start",
  "tool_output",
  "tool_end",
  "cost_update",
  "turn_started",
  "user_message",
  "turn_done",
  "steer_applied",
  "goal_extended",
  "error",
  "session_updated",
  "egress_blocked",
  "approval_required",
  "approval_resolved",
  "approvals_changed",
  "notices_changed",
  "cron_completed",
  "apps_changed",
  "goal_checkin",
  "pty_output",
  "pty_exit",
]);

const stringFields = ["session_id", "text", "reason", "tool_call_id", "id", "data", "name", "arguments"];
const numberFields = ["tokens_in", "tokens_out", "cost_usd"];

function isServerEvent(value: unknown): value is ServerEvent {
  if (value === null || typeof value !== "object") return false;
  const obj = value as Record<string, unknown>;
  if (typeof obj.type !== "string" || !eventTypes.has(obj.type)) return false;
  for (const key of stringFields) {
    if (key in obj && typeof obj[key] !== "string") return false;
  }
  for (const key of numberFields) {
    if (key in obj && typeof obj[key] !== "number") return false;
  }
  return true;
}

async function probeAuth(): Promise<boolean> {
  try {
    const res = await fetch("/api/auth/me", { credentials: "same-origin" });
    return res.status !== 401;
  } catch {
    return true;
  }
}

export class Socket {
  private ws: WebSocket | null = null;
  private handlers = new Set<(event: ServerEvent) => void>();
  private statusHandlers = new Set<(status: SocketStatus) => void>();
  private retry: number | undefined;
  private attempts = 0;
  private closed = true;
  private current: SocketStatus = "closed";
  private sent = new Set<string>();

  // Whether this connection sent the session a message, so the events of its
  // turn, approvals included, arrive here.
  owns(sessionId: string): boolean {
    return this.sent.has(sessionId);
  }

  // Connects. May be called again after close().
  open(): void {
    if (!this.closed) return;
    this.closed = false;
    this.attempts = 0;
    this.current = "closed";
    this.connect();
  }

  get status(): SocketStatus {
    return this.current;
  }

  send(msg: ClientMessage): void {
    if (!this.ws || this.ws.readyState !== WebSocket.OPEN) return;
    this.ws.send(JSON.stringify(msg));
    if (msg.type === "prompt_send" || msg.type === "card_answer") this.sent.add(msg.session_id);
  }

  onEvent(handler: (event: ServerEvent) => void): () => void {
    this.handlers.add(handler);
    return () => {
      this.handlers.delete(handler);
    };
  }

  onStatus(handler: (status: SocketStatus) => void): () => void {
    this.statusHandlers.add(handler);
    return () => {
      this.statusHandlers.delete(handler);
    };
  }

  close(): void {
    this.closed = true;
    if (this.retry !== undefined) {
      window.clearTimeout(this.retry);
      this.retry = undefined;
    }
    this.handlers.clear();
    this.statusHandlers.clear();
    const ws = this.ws;
    this.ws = null;
    if (ws) {
      ws.onopen = null;
      ws.onclose = null;
      ws.onerror = null;
      ws.onmessage = null;
      ws.close();
    }
  }

  private emitStatus(status: SocketStatus): void {
    if (this.current === status) return;
    this.current = status;
    for (const handler of this.statusHandlers) handler(status);
  }

  private connect(): void {
    if (this.closed) return;
    const scheme = location.protocol === "https:" ? "wss:" : "ws:";
    let ws: WebSocket;
    try {
      ws = new WebSocket(`${scheme}//${location.host}/ws`);
    } catch {
      void this.handleClose();
      return;
    }
    this.ws = ws;
    this.sent.clear();
    ws.onopen = () => {
      if (this.ws !== ws) return;
      this.attempts = 0;
      this.emitStatus("open");
    };
    ws.onmessage = (event) => {
      if (typeof event.data !== "string") return;
      let value: unknown;
      try {
        value = JSON.parse(event.data);
      } catch {
        return;
      }
      if (!isServerEvent(value)) return;
      for (const handler of this.handlers) handler(value);
    };
    ws.onerror = () => {
      try {
        ws.close();
      } catch {
      }
    };
    ws.onclose = () => {
      if (this.ws === ws) this.ws = null;
      void this.handleClose();
    };
  }

  private async handleClose(): Promise<void> {
    if (this.closed) return;
    this.emitStatus("closed");
    const authed = await probeAuth();
    if (this.closed) return;
    if (!authed) {
      this.close();
      window.dispatchEvent(new Event("jammy:unauthorized"));
      return;
    }
    this.scheduleReconnect();
  }

  private scheduleReconnect(): void {
    if (this.closed || this.retry !== undefined) return;
    const delay = Math.min(1000 * 2 ** this.attempts, 30000);
    this.attempts += 1;
    this.retry = window.setTimeout(() => {
      this.retry = undefined;
      this.connect();
    }, delay);
  }
}
