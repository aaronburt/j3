import type { ActivityEntry } from "./api";
import type { IconName } from "./icons";

// Plain English for each tool: done, icon, doing, ask. Matches android Words.kt.
const toolLabels: Record<string, [string, IconName, string, string]> = {
  shell_exec: ["Ran a command", "terminal", "Running a command", "Run a command"],
  ssh_exec: ["Ran a command over SSH", "terminal", "Running a command over SSH", "Run a command over SSH"],
  file_read: ["Read a file", "open", "Reading a file", "Read a file"],
  file_write: ["Wrote a file", "edit", "Writing a file", "Write a file"],
  file_patch: ["Edited a file", "edit", "Editing a file", "Edit a file"],
  file_search: ["Searched files", "search", "Searching files", "Search files"],
  web_search: ["Searched the web", "search", "Searching the web", "Search the web"],
  web_fetch: ["Read a web page", "network", "Reading a web page", "Read a web page"],
  web_screenshot: ["Took a screenshot", "network", "Taking a screenshot", "Take a screenshot"],
  browser_open: ["Opened a web page", "network", "Opening a web page", "Open a web page"],
  browser_read: ["Looked at the browser page", "network", "Looking at the browser page", "Look at the browser page"],
  browser_click: ["Clicked on a web page", "network", "Clicking on a web page", "Click on a web page"],
  browser_fill: ["Filled in a web form", "edit", "Filling in a web form", "Fill in a web form"],
  http_request: ["Called an API", "network", "Calling an API", "Call an API"],
  memory_read: ["Read memory", "brain", "Reading memory", "Read memory"],
  memory_append: ["Added to memory", "brain", "Adding to memory", "Add to memory"],
  memory_replace: ["Changed memory", "brain", "Changing memory", "Change memory"],
  memory_move: ["Moved a memory to a topic", "brain", "Moving a memory to a topic", "Move a memory to a topic"],
  skill_load: ["Loaded a skill", "brain", "Loading a skill", "Load a skill"],
  skill_save: ["Saved a skill", "brain", "Saving a skill", "Save a skill"],
  session_search: ["Searched past chats", "history", "Searching past chats", "Search past chats"],
  subagent_run: ["Started subagents", "smart", "Running subagents", "Start subagents"],
  goal_list: ["Checked saved goals", "target", "Checking saved goals", "Check saved goals"],
  goal_create: ["Saved a goal", "target", "Saving a goal", "Save a goal"],
  goal_update: ["Changed a goal", "target", "Changing a goal", "Change a goal"],
  goal_progress: ["Recorded goal progress", "target", "Recording goal progress", "Record goal progress"],
  schedule_list: ["Checked scheduled jobs", "clock", "Checking scheduled jobs", "Check scheduled jobs"],
  schedule_create: ["Scheduled a job", "clock", "Scheduling a job", "Schedule a job"],
  schedule_delete: ["Deleted a scheduled job", "clock", "Deleting a scheduled job", "Delete a scheduled job"],
  previous_report: ["Read the last report", "history", "Reading the last report", "Read the last report"],
  app_list: ["Listed pinned apps", "apps", "Listing pinned apps", "List pinned apps"],
  app_read: ["Read a pinned app", "apps", "Reading a pinned app", "Read a pinned app"],
  app_save: ["Updated a pinned app", "apps", "Updating a pinned app", "Update a pinned app"],
  app_update: ["Refreshed a pinned app", "apps", "Refreshing a pinned app", "Run an app's refresh script"],
  show_card: ["Showed a card", "chat", "Making a card", "Show a card"],
  attach_file: ["Attached a file", "attach", "Attaching a file", "Attach a file"],
  vision_analyze: ["Looked at an image", "open", "Looking at an image", "Look at an image"],
  ocr_extract: ["Read text from a file", "open", "Reading text from a file", "Read text from a file"],
  audio_transcribe: ["Transcribed audio", "play", "Transcribing audio", "Transcribe audio"],
  audio_speak: ["Spoke a reply", "play", "Speaking a reply", "Speak a reply"],
};

export type ToolWords = { done: string; doing: string; ask: string };

export function toolWords(tool: string): ToolWords {
  const known = Object.hasOwn(toolLabels, tool) ? toolLabels[tool] : undefined;
  if (known) return { done: known[0], doing: known[2], ask: known[3] };
  const name = tool || "a tool";
  return { done: `Used ${name}`, doing: `Using ${name}`, ask: `Use ${name}` };
}

/** One line for a run of finished steps: "Ran a command and read a file". */
export function stepsSummary(names: string[]): string {
  const kinds = new Map<string, number>();
  for (const name of names) {
    const { done } = toolWords(name);
    kinds.set(done, (kinds.get(done) ?? 0) + 1);
  }
  const labels = [...kinds].map(([done, n]) => (n > 1 ? `${done} ${n} times` : done));
  if (labels.length === 0) return "Used tools";
  if (labels.length === 1) return labels[0];
  if (labels.length === 2) return `${labels[0]} and ${labels[1][0].toLowerCase()}${labels[1].slice(1)}`;
  return `Did ${names.length} steps`;
}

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
