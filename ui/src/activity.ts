import type { ActivityEntry } from "./api";
import type { IconName } from "./icons";

const toolLabels: Record<string, [string, IconName]> = {
  shell_exec: ["Ran a command", "terminal"],
  ssh_exec: ["Ran a command over SSH", "terminal"],
  file_read: ["Read a file", "open"],
  file_write: ["Wrote a file", "edit"],
  file_patch: ["Edited a file", "edit"],
  file_search: ["Searched files", "search"],
  web_search: ["Searched the web", "search"],
  web_fetch: ["Read a web page", "network"],
  web_screenshot: ["Took a screenshot", "network"],
  browser_open: ["Opened a web page", "network"],
  browser_read: ["Looked at the browser page", "network"],
  browser_click: ["Clicked on a web page", "network"],
  browser_fill: ["Filled in a web form", "edit"],
  http_request: ["Called an API", "network"],
  memory_read: ["Read memory", "brain"],
  memory_append: ["Added to memory", "brain"],
  memory_replace: ["Changed memory", "brain"],
  skill_load: ["Loaded a skill", "brain"],
  skill_save: ["Saved a skill", "brain"],
  session_search: ["Searched past chats", "history"],
  subagent_run: ["Started subagents", "smart"],
  goal_list: ["Checked saved goals", "target"],
  goal_create: ["Saved a goal", "target"],
  goal_update: ["Changed a goal", "target"],
  goal_progress: ["Recorded goal progress", "target"],
  schedule_list: ["Checked scheduled jobs", "clock"],
  schedule_create: ["Scheduled a job", "clock"],
  schedule_delete: ["Deleted a scheduled job", "clock"],
  previous_report: ["Read the last report", "history"],
  app_list: ["Listed pinned apps", "apps"],
  app_read: ["Read a pinned app", "apps"],
  app_save: ["Updated a pinned app", "apps"],
  attach_file: ["Attached a file", "attach"],
  vision_analyze: ["Looked at an image", "open"],
  ocr_extract: ["Read text from a file", "open"],
  audio_transcribe: ["Transcribed audio", "play"],
  audio_speak: ["Spoke a reply", "play"],
};

export function describe(entry: ActivityEntry): { title: string; icon: IconName } {
  if (entry.type === "run") return { title: "Started a scheduled run", icon: "clock" };
  if (entry.type === "network") {
    return { title: entry.status === "blocked" ? "Network request blocked" : "Network request", icon: "network" };
  }
  const known = entry.tool ? toolLabels[entry.tool] : undefined;
  if (known) return { title: known[0], icon: known[1] };
  return { title: `Used ${entry.tool || "a tool"}`, icon: "auto" };
}

export type ActivityItem = { kind: "entry"; entry: ActivityEntry } | { kind: "network"; id: string; entries: ActivityEntry[] };

/** Folds runs of network requests with the same outcome into one item, so they do not bury the actions. */
export function collapseNetwork(entries: ActivityEntry[]): ActivityItem[] {
  const items: ActivityItem[] = [];
  for (const entry of entries) {
    const last = items[items.length - 1];
    if (entry.type !== "network") {
      items.push({ kind: "entry", entry });
    } else if (last?.kind === "network" && last.entries[0].status === entry.status && dayKey(last.entries[0]) === dayKey(entry)) {
      last.entries.push(entry);
    } else {
      items.push({ kind: "network", id: entry.id, entries: [entry] });
    }
  }
  return items;
}

/** The distinct hosts of network entries, e.g. "a.com, b.com and 3 more". */
export function hostList(entries: ActivityEntry[], max = 3): string {
  const hosts = [...new Set(entries.map((e) => e.summary.slice(e.summary.indexOf(" ") + 1)))];
  const shown = hosts.slice(0, max).join(", ");
  return hosts.length > max ? `${shown} and ${hosts.length - max} more` : shown;
}

function dayKey(entry: ActivityEntry): string {
  return new Date(entry.created_at).toDateString();
}

export function dayLabel(iso: string, now: Date = new Date()): string {
  const d = new Date(iso);
  if (d.toDateString() === now.toDateString()) return "Today";
  const yesterday = new Date(now.getFullYear(), now.getMonth(), now.getDate() - 1);
  if (d.toDateString() === yesterday.toDateString()) return "Yesterday";
  return d.toLocaleDateString([], { weekday: "short", month: "short", day: "numeric" });
}

export function groupByDay(items: ActivityItem[], now: Date = new Date()): { day: string; items: ActivityItem[] }[] {
  const days: { day: string; items: ActivityItem[] }[] = [];
  for (const item of items) {
    const day = dayLabel(item.kind === "entry" ? item.entry.created_at : item.entries[0].created_at, now);
    const last = days[days.length - 1];
    if (last?.day === day) last.items.push(item);
    else days.push({ day, items: [item] });
  }
  return days;
}
