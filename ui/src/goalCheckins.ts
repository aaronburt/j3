import type { GoalJSON, GoalNoteJSON } from "./api";
import { describeSchedule } from "./goalSchedule";
import { clockTime } from "./time";

export type Checkin = {
  key: string;
  at: string;
  /** The line shown while it is closed. */
  headline: string;
  summary: string;
  steps: string[];
  /** Its other entries, for a check-in that has no summary. */
  earlier: string[];
};

/** A goal's log, one item to a check-in, newest first. Entries written outside a check-in stand alone. */
export function groupCheckins(notes: GoalNoteJSON[]): Checkin[] {
  const groups = new Map<string, GoalNoteJSON[]>();
  for (const n of notes) {
    const key = n.checkin_at ?? `note-${n.id}`;
    groups.set(key, [...(groups.get(key) ?? []), n]);
  }
  return [...groups]
    .map(([key, entries]) => {
      const last = entries.findLast((n) => n.summary) ?? entries[entries.length - 1];
      return {
        key,
        at: last.created_at,
        headline: last.note,
        summary: last.summary,
        steps: [...new Set(entries.flatMap((n) => n.steps))],
        earlier: entries.filter((n) => n !== last).map((n) => n.note),
      };
    })
    .reverse();
}

/** How a goal's regular check-ins read in the middle of a sentence, or "" when it has none. */
const regular = (goal: GoalJSON) => (goal.schedule ? describeSchedule(goal.schedule).replace(/^(Daily|Weekdays|Monthly)\b/, (w) => w.toLowerCase()) : "");

const schedule = (goal: GoalJSON) => (goal.schedule ? `Checks in ${regular(goal)}` : "No regular check-ins");

const ahead = (iso: string | null, now: Date) => iso !== null && Date.parse(iso) > now.getTime();

/** Where a goal stands, for its row in the list. */
export function goalStatus(goal: GoalJSON): { text: string; urgent: boolean } {
  if (goal.last_check_status === "running") return { text: "Checking in now", urgent: true };
  if (goal.question) return { text: "Needs your answer", urgent: true };
  if (goal.status === "paused") return { text: "Paused", urgent: false };
  if (goal.status === "done") return { text: "Done", urgent: false };
  if (goal.resume_at && Date.parse(goal.resume_at) > Date.now()) return { text: `Waiting until ${clockTime(goal.resume_at)}`, urgent: false };
  return { text: schedule(goal), urgent: false };
}

const dayMonth = (d: Date) => d.toLocaleDateString([], { day: "numeric", month: "long" });

/** The line under a goal's title: where it stands and, while it waits, what for. */
export function goalHeadline(goal: GoalJSON, now = new Date()): { text: string; urgent: boolean } {
  const status = goalStatus(goal);
  if (status.urgent || goal.status !== "active") return status;
  const held = goal.plan.filter((s) => !s.done && s.blocked);
  const why = (held.find((s) => s.waiting_on === "date") ?? held[0])?.blocked ?? "";
  if (goal.resume_at && ahead(goal.resume_at, now)) {
    const at = new Date(goal.resume_at);
    const until = at.toDateString() === now.toDateString() ? clockTime(goal.resume_at, now) : dayMonth(at);
    return { text: `Waiting until ${until}${why ? `: ${why}` : ""}`, urgent: false };
  }
  if (goal.resume_at) return { text: "Carries on shortly", urgent: false };
  return { text: why ? `Waiting: ${why}` : "In progress", urgent: false };
}

/** Whole days from now to a date, by the calendar. */
function daysTo(date: Date, now: Date): number {
  const day = (d: Date) => Date.UTC(d.getFullYear(), d.getMonth(), d.getDate());
  return Math.round((day(date) - day(now)) / 86_400_000);
}

function span(days: number): string {
  const [n, unit] = days < 21 ? [days, "day"] : days < 70 ? [Math.round(days / 7), "week"] : days < 700 ? [Math.round(days / 30.44), "month"] : [Math.round(days / 365.25), "year"];
  return `${n} ${unit}${n === 1 ? "" : "s"}`;
}

export type GoalDate = { value: string; note: string; warn?: boolean };

/** When the user wants a goal reached by, and how long that leaves. */
export function goalDeadline(goal: GoalJSON, now = new Date()): GoalDate {
  if (goal.deadline === "none") return { value: "None", note: "This goal has no end date" };
  const [y, m, d] = goal.deadline.split("-").map(Number);
  if (!y || !m || !d) return { value: "Not set yet", note: goal.status === "active" ? "Jammy asks you, or add one with Edit" : "Add one with Edit" };
  const date = new Date(y, m - 1, d);
  const value = date.toLocaleDateString([], { day: "numeric", month: "long", year: "numeric" });
  if (goal.status === "done") return { value, note: goal.deadline_why };
  const days = daysTo(date, now);
  const left = days < 0 ? `${span(-days)} over` : days === 0 ? "Today" : days === 1 ? "Tomorrow" : `${span(days)} left`;
  return { value, note: goal.deadline_why ? `${left} · ${goal.deadline_why}` : left, warn: days < 0 };
}

/** When Jammy next looks at a goal, and how often after that. */
export function goalNextCheck(goal: GoalJSON, now = new Date()): GoalDate {
  if (goal.status === "done") return { value: "None", note: "This goal is done" };
  if (goal.status === "paused") return { value: "None while paused", note: "Resume it to carry on" };
  const often = regular(goal);
  const then = often ? `Then ${often}` : "No regular check-ins";
  if (goal.last_check_status === "running") return { value: "Checking now", note: then };
  if (goal.question) return { value: "As soon as you answer", note: often ? `Also ${often}` : then };
  const next = [goal.resume_at, goal.next_check_at].filter((t) => t !== null).sort((a, b) => Date.parse(a) - Date.parse(b))[0];
  if (!next) return { value: "When you ask", note: then };
  if (!ahead(next, now)) return { value: "In a few minutes", note: then };
  const at = new Date(next);
  const days = daysTo(at, now);
  const time = at.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  const value = days === 0 ? `Today, ${time}` : days === 1 ? `Tomorrow, ${time}` : `${at.toLocaleDateString([], { weekday: "long", day: "numeric", month: "long" })}, ${time}`;
  // The regular check-in itself needs no "then".
  const rest = goal.next_check_at === next && often ? often[0].toUpperCase() + often.slice(1) : then;
  return { value, note: days > 1 ? `In ${span(days)}. ${rest}` : rest };
}
