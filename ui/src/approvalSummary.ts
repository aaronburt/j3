import { describeSchedule } from "./goalSchedule";
import { parseArguments } from "./messages";

// What the one-line approval card says before it is opened.
export type ApprovalSummary = { title: string; detail: string; open: boolean };

const titles: Record<string, string> = {
  shell_exec: "Run this command",
  ssh_exec: "Run over SSH",
  apt_install: "Install in the sandbox",
  web_fetch: "Fetch this page",
  web_screenshot: "Screenshot this page",
  browser_open: "Open this page",
  browser_click: "Press this on a web page",
  browser_fill: "Fill in a web page",
  http_request: "Send this request",
  file_write: "Write a file",
  file_patch: "Edit a file",
  memory_append: "Remember this",
  memory_replace: "Change a memory",
  skill_save: "Save a skill",
  goal_create: "Create a goal",
  goal_update: "Change a goal",
  schedule_create: "Schedule a job",
  schedule_delete: "Delete a job",
};

// For these the arguments are the action, so the card opens by itself unless
// its line already shows all of them.
const literal = new Set(["shell_exec", "ssh_exec", "apt_install", "web_fetch", "web_screenshot", "browser_open", "browser_click", "browser_fill", "http_request"]);

const lineLimit = 160;

export function scheduleWords(schedule: string, zone?: string): string {
  const bare = schedule.replace(/^CRON_TZ=\S+ /, "");
  if (/^\d{1,2} \* \* \* \*$/.test(bare)) return "every hour";
  const hours = /^\d{1,2} \*\/(\d{1,2}) \* \* \*$/.exec(bare);
  if (hours) return `every ${hours[1]} hours`;
  return describeSchedule(schedule, zone);
}

function argumentText(preview: string): string {
  if (!preview.startsWith("{")) return preview;
  const args = parseArguments(preview);
  if (!args) return preview;
  const values = Object.values(args);
  // One text argument is shown as itself; more than one stays as written, so
  // nothing that would be sent is left out of the line.
  return values.length === 1 && typeof values[0] === "string" ? values[0] : preview;
}

export function approvalSummary(tool: string, preview: string, zone?: string): ApprovalSummary {
  const title = titles[tool] ?? `Use ${tool}`;
  if (tool === "schedule_create" && !preview.startsWith("{")) {
    const [name = "", when = ""] = preview.split("\n");
    const once = when.endsWith(" (once)");
    const words = once ? `once, ${when.slice(0, -" (once)".length)}` : scheduleWords(when, zone);
    return { title, detail: [name, words].filter(Boolean).join(", "), open: false };
  }
  const text = argumentText(preview).trim();
  const [first = ""] = text.split("\n");
  const whole = text === first && first.length <= lineLimit;
  const detail = first.length > lineLimit ? `${first.slice(0, lineLimit)}…` : first;
  // A tool this list does not know cannot be summed up, so it opens too.
  return { title, detail, open: !whole && (literal.has(tool) || !(tool in titles)) };
}

/**
 * What an approval would run, in full: the command, address or path first, then
 * every other argument, so nothing being approved is left out of sight.
 */
export function approvalDetail(preview: string): { main: string; rest: string[] } {
  const args = preview.startsWith("{") ? parseArguments(preview) : null;
  if (!args) return { main: preview, rest: [] };
  const key = ["command", "url", "path"].find((k) => typeof args[k] === "string" && args[k] !== "") ?? (Object.keys(args).length === 1 ? Object.keys(args)[0] : undefined);
  if (key === undefined || typeof args[key] !== "string") return { main: preview, rest: [] };
  const rest = Object.entries(args)
    .filter(([k]) => k !== key)
    .map(([k, v]) => `${k}: ${typeof v === "string" ? v : JSON.stringify(v)}`);
  return { main: args[key] as string, rest };
}

/** Where an approved call takes effect, when that is worth saying. */
export function runsWhere(tool: string): string {
  if (tool === "shell_exec") return "Runs in Jammy's sandbox";
  if (tool === "ssh_exec") return "Runs on your server over SSH";
  if (tool === "apt_install") return "Installs as root in Jammy's sandbox";
  return "";
}
