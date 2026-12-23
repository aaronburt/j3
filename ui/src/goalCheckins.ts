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

function schedule(goal: GoalJSON): string {
  if (!goal.schedule) return "Checks in only when you ask";
  return `Checks in ${describeSchedule(goal.schedule).replace(/^(Daily|Weekdays)\b/, (w) => w.toLowerCase())}`;
}

/** Where a goal stands, for its row in the list. */
export function goalStatus(goal: GoalJSON): { text: string; urgent: boolean } {
  if (goal.last_check_status === "running") return { text: "Checking in now", urgent: true };
  if (goal.question) return { text: "Needs your answer", urgent: true };
  if (goal.status === "paused") return { text: "Paused", urgent: false };
  if (goal.status === "done") return { text: "Done", urgent: false };
  if (goal.resume_at && Date.parse(goal.resume_at) > Date.now()) return { text: `Waiting until ${clockTime(goal.resume_at)}`, urgent: false };
  return { text: schedule(goal), urgent: false };
}

/** When Jammy next looks at a goal, for the line under its title. */
export function goalWhen(goal: GoalJSON): string {
  if (goal.status !== "active") return goal.status === "done" ? "Done" : "Paused";
  const parts = [schedule(goal)];
  if (goal.resume_at) parts.push(Date.parse(goal.resume_at) > Date.now() ? `looks again ${clockTime(goal.resume_at)}` : "carries on at the next heartbeat");
  return parts.join(" · ");
}
