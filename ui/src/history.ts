import type { Session } from "./api";

export const SUBAGENT_PREFIX = "[subagent]";
export const CRON_PREFIX = "[cron]";

export type SessionKind = "chat" | "subagent" | "cron";

export function sessionKind(s: Pick<Session, "title">): SessionKind {
  if (s.title.startsWith(CRON_PREFIX)) return "cron";
  if (s.title.startsWith(SUBAGENT_PREFIX)) return "subagent";
  return "chat";
}

/** Strip the machine prefix; the sidebar shows kind with an icon or chip instead. */
export function displayTitle(s: Pick<Session, "title">): string {
  const kind = sessionKind(s);
  if (kind === "chat") return s.title;
  const prefix = kind === "cron" ? CRON_PREFIX : SUBAGENT_PREFIX;
  return s.title.slice(prefix.length).trim() || (kind === "cron" ? "Scheduled run" : "Subagent");
}

export type HistoryGroups<T extends Session> = {
  /** Top-level chats (and subagent sessions whose parent is gone), newest first. */
  chats: T[];
  /** Subagent sessions keyed by parent chat id. */
  subagents: Map<string, T[]>;
  cron: T[];
};

export function groupSessions<T extends Session>(sessions: T[]): HistoryGroups<T> {
  const ids = new Set(sessions.map((s) => s.id));
  const chats: T[] = [];
  const subagents = new Map<string, T[]>();
  const cron: T[] = [];
  for (const s of sessions) {
    const kind = sessionKind(s);
    if (kind === "cron") cron.push(s);
    else if (kind === "subagent" && s.parentId && ids.has(s.parentId)) {
      const list = subagents.get(s.parentId) ?? [];
      list.push(s);
      subagents.set(s.parentId, list);
    } else chats.push(s);
  }
  return { chats, subagents, cron };
}
