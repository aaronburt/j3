import type { AttachmentJSON, ChatItem, MessageJSON, SearchResult, ToolKind } from "./api";

export type ToolItem = Extract<ChatItem, { type: "tool" }>;

const exitPattern = /\[exit (-?\d+)\]/;

function asRecord(value: unknown): Record<string, unknown> | null {
  return value !== null && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : null;
}

export function toolKind(name: string): ToolKind {
  if (name === "web_search") return "search";
  if (name === "web_fetch") return "fetch";
  return "shell";
}

export function parseArguments(raw: string): Record<string, unknown> | null {
  try {
    return asRecord(JSON.parse(raw));
  } catch {
    return null;
  }
}

function stringField(args: Record<string, unknown> | null, key: string): string {
  const value = args?.[key];
  return typeof value === "string" ? value : "";
}

export function toolArg(name: string, raw: string): string {
  const args = parseArguments(raw);
  if (!args) return raw;
  if (name === "shell_exec") return stringField(args, "command");
  if (name === "file_search") return stringField(args, "pattern");
  if (name.startsWith("file_")) return stringField(args, "path");
  if (name === "web_search") return stringField(args, "query");
  if (name === "web_fetch" || name === "web_screenshot") return stringField(args, "url");
  if (name === "attach_file" || name === "vision_analyze" || name === "ocr_extract" || name === "audio_transcribe") return stringField(args, "path");
  if (name === "mcp_read_resource") return stringField(args, "uri");
  if (name === "audio_speak") return stringField(args, "text").slice(0, 80);
  return raw;
}

export function outputOk(text: string): boolean | undefined {
  const match = exitPattern.exec(text);
  if (!match) return undefined;
  return match[1] === "0";
}

export function outputSummary(kind: ToolKind, text: string): string {
  if (kind !== "shell") return "";
  const match = exitPattern.exec(text);
  return match ? match[0] : "";
}

export function toolItem(name: string, rawArguments: string): ToolItem {
  return {
    type: "tool",
    kind: toolKind(name),
    name,
    arg: toolArg(name, rawArguments),
    summary: "",
    body: [],
  };
}

function toolCalls(payload: unknown): { id: string; name: string; arguments: string }[] {
  const obj = asRecord(payload);
  if (!obj || !Array.isArray(obj.tool_calls)) return [];
  const out: { id: string; name: string; arguments: string }[] = [];
  for (const entry of obj.tool_calls) {
    const call = asRecord(entry);
    const fn = call ? asRecord(call.function) : null;
    if (!call || !fn) continue;
    out.push({
      id: typeof call.id === "string" ? call.id : "",
      name: typeof fn.name === "string" ? fn.name : "",
      arguments: typeof fn.arguments === "string" ? fn.arguments : "",
    });
  }
  return out;
}

function payloadAttachments(payload: unknown): AttachmentJSON[] | undefined {
  const obj = asRecord(payload);
  if (!obj || !Array.isArray(obj.attachments)) return undefined;
  const out: AttachmentJSON[] = [];
  for (const entry of obj.attachments) {
    const rec = asRecord(entry);
    if (!rec || typeof rec.path !== "string" || rec.path === "") continue;
    out.push({
      name: typeof rec.name === "string" && rec.name !== "" ? rec.name : rec.path.split("/").pop() || rec.path,
      path: rec.path,
      content_type: typeof rec.content_type === "string" ? rec.content_type : undefined,
    });
  }
  return out.length > 0 ? out : undefined;
}

export type MediaNote = { source: string; kind: string; text: string };

const mediaBlockPattern = /<untrusted_media_content([^>]*)>\n?([\s\S]*?)\n?<\/untrusted_media_content>/gi;

export function splitUserMessage(text: string): { display: string; notes: MediaNote[] } {
  const notes: MediaNote[] = [];
  let cleaned = text.replace(mediaBlockPattern, (_full, attrs: string, inner: string) => {
    const srcMatch = /source="([^"]*)"/.exec(attrs);
    const kindMatch = /kind="([^"]*)"/.exec(attrs);
    notes.push({
      source: srcMatch ? decodeEntities(srcMatch[1]) : "",
      kind: kindMatch ? decodeEntities(kindMatch[1]) : "media",
      text: inner.trim(),
    });
    return "";
  });
  cleaned = cleaned.replace(/^Files uploaded to the workspace:\n(?:- .+\n)+\n?/i, "");
  cleaned = cleaned.replace(/\n{3,}/g, "\n\n").trim();
  return { display: cleaned, notes };
}

const blockedPrefix = "blocked by bot protection";
const openWrapper = "<untrusted_web_content";
const closeWrapper = "</untrusted_web_content>";

function unwrap(text: string): { inner: string; source: string } | null {
  const trimmed = text.trim();
  if (!trimmed.toLowerCase().startsWith(openWrapper)) return null;
  const openEnd = trimmed.indexOf(">");
  if (openEnd < 0) return null;
  const closeIndex = trimmed.toLowerCase().lastIndexOf(closeWrapper);
  if (closeIndex <= openEnd) return null;
  const open = trimmed.slice(0, openEnd + 1);
  const match = /source="([^"]*)"/.exec(open);
  const source = match ? decodeEntities(match[1]) : "";
  const inner = trimmed.slice(openEnd + 1, closeIndex);
  return { inner: inner.replace(/^\r?\n/, "").replace(/\r?\n$/, ""), source };
}

function decodeEntities(value: string): string {
  return value
    .replaceAll("&quot;", '"')
    .replaceAll("&lt;", "<")
    .replaceAll("&gt;", ">")
    .replaceAll("&amp;", "&");
}

function sliceChars(value: string, max: number): string {
  const chars = Array.from(value);
  return chars.length <= max ? value : chars.slice(0, max).join("");
}

function parseSearchOutput(text: string): { results: SearchResult[]; summary: string } {
  const trimmed = text.trim();
  if (trimmed === "no results") return { results: [], summary: "0 results" };
  const wrapped = unwrap(text);
  if (!wrapped) return { results: [], summary: trimmed };
  const results: SearchResult[] = [];
  let active = false;
  let title = "";
  let url = "";
  let snippet = "";
  const flush = () => {
    if (!active) return;
    results.push({ title, url, snippet });
    active = false;
    title = "";
    url = "";
    snippet = "";
  };
  for (const raw of wrapped.inner.split("\n")) {
    const line = raw.replace(/\r$/, "");
    const trimmedLine = line.trim();
    if (trimmedLine === "") continue;
    const match = /^\d+\. (.*)$/.exec(line);
    if (match) {
      flush();
      active = true;
      title = match[1];
      continue;
    }
    if (!active) continue;
    if (url === "") url = trimmedLine;
    else if (snippet === "") snippet = trimmedLine;
    else snippet = `${snippet} ${trimmedLine}`;
  }
  flush();
  return { results, summary: `${results.length} results` };
}

function parseFetchOutput(text: string): { body: string[]; summary: string } {
  const trimmed = text.trim();
  if (trimmed.startsWith(blockedPrefix)) return { body: [], summary: trimmed };
  const wrapped = unwrap(text);
  if (!wrapped) return { body: trimmed === "" ? [] : [sliceChars(trimmed, 600)], summary: "" };
  return { body: [sliceChars(wrapped.inner.trim(), 600), wrapped.source], summary: "" };
}

const attachedPattern = /^attached (\/workspace\/uploads\/[^\s/]+) \(([^,)]+),/;

function parseAttachOutput(text: string): AttachmentJSON[] | undefined {
  const match = attachedPattern.exec(text.trim());
  if (!match) return undefined;
  return [{ name: match[1].split("/").pop() ?? match[1], path: match[1], content_type: match[2] }];
}

export function applyToolOutput(item: ToolItem, text: string): ToolItem {
  if (item.name === "attach_file") {
    return { ...item, body: text.split("\n"), ok: undefined, summary: "", attachments: parseAttachOutput(text) };
  }
  if (item.kind === "search") {
    const parsed = parseSearchOutput(text);
    return { ...item, body: [], results: parsed.results, summary: parsed.summary, ok: undefined };
  }
  if (item.kind === "fetch") {
    const parsed = parseFetchOutput(text);
    return { ...item, body: parsed.body, summary: parsed.summary, ok: undefined };
  }
  return { ...item, body: text.split("\n"), ok: outputOk(text), summary: outputSummary(item.kind, text) };
}

function fillToolOutput(item: ToolItem, text: string): void {
  const updated = applyToolOutput(item, text);
  item.body = updated.body;
  item.results = updated.results;
  item.summary = updated.summary;
  item.ok = updated.ok;
  item.attachments = updated.attachments;
}

export function toChatItems(rows: MessageJSON[]): ChatItem[] {
  const items: ChatItem[] = [];
  const tools = new Map<string, ToolItem>();

  for (const row of rows) {
    if (row.role === "user") {
      const attachments = payloadAttachments(row.payload);
      items.push({ type: "user", id: row.id, at: row.created_at, text: row.text, attachments, ...(row.card_answer ? { answer: row.card_answer } : {}) });
      continue;
    }
    if (row.role === "assistant") {
      if (row.text !== "") {
        items.push({ type: "assistant", id: row.id, at: row.created_at, text: row.text, tokensIn: row.tokens_in, tokensOut: row.tokens_out, costUsd: row.cost_usd });
      }
      for (const call of toolCalls(row.payload)) {
        const item = { ...toolItem(call.name, call.arguments), id: row.id };
        items.push(item);
        if (call.id !== "") {
          tools.set(call.id, item);
        }
      }
      continue;
    }
    if (row.role === "tool") {
      const item = row.tool_call_id ? tools.get(row.tool_call_id) : undefined;
      if (item && row.card) {
        items[items.indexOf(item)] = { type: "card", id: item.id, card: row.card };
      } else if (item) {
        fillToolOutput(item, row.text);
      }
    }
  }

  return items;
}

/** Parses a "/goal <task>" message; returns the task, or null when it is not one. */
export function parseGoalCommand(text: string): string | null {
  const m = /^\/goal(?:\s+([\s\S]*))?$/i.exec(text.trim());
  if (!m) return null;
  const task = (m[1] ?? "").trim();
  return task === "" ? null : task;
}

export type SlashCommand = { name: string; hint: string };

export const SLASH_COMMANDS: SlashCommand[] = [
  { name: "/goal", hint: "Work on a task until it is done, extending the step cap as needed" },
];

/** Commands to suggest for a draft that is a lone "/word" being typed; empty otherwise. */
export function matchSlashCommands(draft: string): SlashCommand[] {
  if (!/^\/[a-z]*$/i.test(draft)) return [];
  const prefix = draft.toLowerCase();
  return SLASH_COMMANDS.filter((c) => c.name.startsWith(prefix) && c.name !== prefix);
}

export const MENTION_COMMANDS: SlashCommand[] = [
  { name: "@secret", hint: "Store a key the model can use but never see" },
];

/** Mention commands to suggest for a draft that is a lone "@word" being typed; empty otherwise. */
export function matchMentionCommands(draft: string): SlashCommand[] {
  if (!/^@[a-z]*$/i.test(draft)) return [];
  const prefix = draft.toLowerCase();
  return MENTION_COMMANDS.filter((c) => c.name.startsWith(prefix));
}

/** Splits a comma/space separated host list into trimmed, lowercase, de-duplicated hosts. */
export function parseHosts(raw: string): string[] {
  return [...new Set(raw.split(/[\s,]+/).map((h) => h.trim().toLowerCase()).filter(Boolean))];
}

/** The placeholder the model sees in place of a secret's value. */
export function secretPlaceholder(name: string): string {
  return `{{secret:${name}}}`;
}

export type ApprovalItem = Extract<ChatItem, { type: "approval" }>;

// A turn replayed after a reconnect repeats its waiting approvals, so a request
// already on screen is replaced rather than shown twice.
export function upsertApproval(items: ChatItem[], approval: ApprovalItem): ChatItem[] {
  const i = items.findIndex((x) => x.type === "approval" && x.toolCallId === approval.toolCallId);
  return i < 0 ? [...items, approval] : items.map((x, j) => (j === i ? approval : x));
}

// On reconnect the server replays whatever is still waiting; anything else was
// answered or ended while this device was away.
export function dropPendingApprovals(items: ChatItem[]): ChatItem[] {
  const next = items.filter((x) => x.type !== "approval" || x.state !== "pending");
  return next.length === items.length ? items : next;
}
