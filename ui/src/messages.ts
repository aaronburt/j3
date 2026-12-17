import type { ChatItem, MessageJSON, ToolKind } from "./api";

export type ToolItem = Extract<ChatItem, { type: "tool" }>;

const exitPattern = /\[exit (-?\d+)\]/;

function asRecord(value: unknown): Record<string, unknown> | null {
  return value !== null && typeof value === "object" ? (value as Record<string, unknown>) : null;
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
  if (name === "web_fetch") return stringField(args, "url");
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

function fillToolOutput(item: ToolItem, text: string): void {
  item.body = text.split("\n");
  item.ok = outputOk(text);
  item.summary = outputSummary(item.kind, text);
}

export function toChatItems(rows: MessageJSON[]): ChatItem[] {
  const items: ChatItem[] = [];
  const tools = new Map<string, ToolItem>();

  for (const row of rows) {
    if (row.role === "user") {
      items.push({ type: "user", text: row.text });
      continue;
    }
    if (row.role === "assistant") {
      if (row.text !== "") {
        items.push({ type: "assistant", text: row.text });
      }
      for (const call of toolCalls(row.payload)) {
        const item = toolItem(call.name, call.arguments);
        items.push(item);
        if (call.id !== "") {
          tools.set(call.id, item);
        }
      }
      continue;
    }
    if (row.role === "tool") {
      const item = row.tool_call_id ? tools.get(row.tool_call_id) : undefined;
      if (item) {
        fillToolOutput(item, row.text);
      }
    }
  }

  return items;
}
