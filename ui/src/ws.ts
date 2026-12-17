type EventFields = {
  session_id?: string;
  text?: string;
  tool_call_id?: string;
  id?: string;
  data?: string;
  name?: string;
  arguments?: string;
  tokens_in?: number;
  tokens_out?: number;
  cost_usd?: number;
};

export type ServerEvent =
  | (EventFields & { type: "token_delta" })
  | (EventFields & { type: "tool_start" })
  | (EventFields & { type: "tool_output" })
  | (EventFields & { type: "tool_end" })
  | (EventFields & { type: "cost_update" })
  | (EventFields & { type: "turn_done" })
  | (EventFields & { type: "error" })
  | (EventFields & { type: "session_updated" })
  | (EventFields & { type: "egress_blocked" })
  | (EventFields & { type: "approval_required" })
  | (EventFields & { type: "cron_completed" })
  | (EventFields & { type: "pty_output" });

export type ClientMessage =
  | { type: "prompt_send"; session_id: string; prompt: string }
  | { type: "turn_cancel" }
  | { type: "approval_reply"; tool_call_id: string; approve: boolean }
  | { type: "pty_attach"; id: string }
  | { type: "pty_input"; id: string; data: string }
  | { type: "pty_resize"; id: string; cols: number; rows: number }
  | { type: "pty_detach"; id: string };

const eventTypes = new Set<string>([
  "token_delta",
  "tool_start",
  "tool_output",
  "tool_end",
  "cost_update",
  "turn_done",
  "error",
  "session_updated",
  "egress_blocked",
  "approval_required",
  "cron_completed",
  "pty_output",
]);

const stringFields = ["session_id", "text", "tool_call_id", "id", "data", "name", "arguments"];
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

export class Socket {
  private ws: WebSocket | null = null;
  private handlers = new Set<(event: ServerEvent) => void>();
  private queue: ClientMessage[] = [];
  private retry: number | undefined;
  private closed = false;

  constructor() {
    this.connect();
  }

  send(msg: ClientMessage): void {
    if (this.ws && this.ws.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify(msg));
      return;
    }
    this.queue.push(msg);
  }

  onEvent(handler: (event: ServerEvent) => void): () => void {
    this.handlers.add(handler);
    return () => {
      this.handlers.delete(handler);
    };
  }

  close(): void {
    this.closed = true;
    if (this.retry !== undefined) {
      window.clearTimeout(this.retry);
      this.retry = undefined;
    }
    this.queue = [];
    this.handlers.clear();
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

  private connect(): void {
    if (this.closed) return;
    const scheme = location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(`${scheme}//${location.host}/ws`);
    this.ws = ws;
    ws.onopen = () => {
      for (const msg of this.queue) ws.send(JSON.stringify(msg));
      this.queue = [];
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
      ws.close();
    };
    ws.onclose = () => {
      if (this.ws === ws) this.ws = null;
      this.scheduleReconnect();
    };
  }

  private scheduleReconnect(): void {
    if (this.closed || this.retry !== undefined) return;
    this.retry = window.setTimeout(() => {
      this.retry = undefined;
      this.connect();
    }, 1000);
  }
}
