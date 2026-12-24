export type Frequency = "daily" | "weekdays" | "weekly" | "manual" | "custom";

export type ScheduleForm = { frequency: Frequency; time: string; day: number; custom: string };

export const WEEKDAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];

export const defaultSchedule: ScheduleForm = { frequency: "weekly", time: "09:00", day: 1, custom: "" };

export const browserZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";

let chosenZone = "";

/** Sets the zone core reads the user's times in, which may differ from the browser's. */
export function setUserZone(zone: string) {
  chosenZone = zone;
}

export const userZone = () => chosenZone || browserZone();

/** A schedule without the prefix naming the user's own zone. */
export function localSchedule(schedule: string, zone: string = userZone()): string {
  const prefix = `CRON_TZ=${zone} `;
  return schedule.startsWith(prefix) ? schedule.slice(prefix.length) : schedule;
}

/** The cron expression for a form, fired at local time in zone. */
export function buildSchedule(f: ScheduleForm, zone: string = userZone()): string {
  if (f.frequency === "manual") return "";
  if (f.frequency === "custom") return f.custom.trim();
  const [hour, minute] = f.time.split(":").map(Number);
  const day = f.frequency === "daily" ? "*" : f.frequency === "weekdays" ? "1-5" : String(f.day);
  return `CRON_TZ=${zone} ${minute || 0} ${hour || 0} * * ${day}`;
}

type Simple = { zone: string; time: string; days: string };

function simple(schedule: string): Simple | null {
  const m = /^(?:CRON_TZ=(\S+) )?(\d{1,2}) (\d{1,2}) \* \* (\*|1-5|[0-6])$/.exec(schedule);
  if (!m) return null;
  const time = `${m[3].padStart(2, "0")}:${m[2].padStart(2, "0")}`;
  return { zone: m[1] ?? "UTC", time, days: m[4] };
}

/** The form for a stored schedule. Anything a preset cannot hold exactly stays custom. */
export function parseSchedule(schedule: string, zone: string = userZone()): ScheduleForm {
  if (!schedule) return { ...defaultSchedule, frequency: "manual" };
  const s = simple(schedule);
  if (!s || s.zone !== zone) return { ...defaultSchedule, frequency: "custom", custom: schedule };
  const frequency = s.days === "*" ? "daily" : s.days === "1-5" ? "weekdays" : "weekly";
  return { frequency, time: s.time, day: frequency === "weekly" ? Number(s.days) : 1, custom: "" };
}

const ordinal = (n: number) => `${n}${n % 100 > 10 && n % 100 < 14 ? "th" : (["th", "st", "nd", "rd"][n % 10] ?? "th")}`;

export function describeSchedule(schedule: string, zone: string = userZone()): string {
  if (!schedule) return "No regular check-ins";
  const s = simple(schedule);
  if (!s) {
    const m = /^(?:CRON_TZ=(\S+) )?(\d{1,2}) (\d{1,2}) ([1-9]|[12]\d|3[01]) \* \*$/.exec(schedule);
    if (!m) return schedule;
    const at = m[1] ?? "UTC";
    return `Monthly on the ${ordinal(Number(m[4]))} at ${m[3].padStart(2, "0")}:${m[2].padStart(2, "0")}${at === zone ? "" : ` ${at}`}`;
  }
  const days = s.days === "*" ? "Daily" : s.days === "1-5" ? "Weekdays" : `${WEEKDAYS[Number(s.days)]}s`;
  return `${days} at ${s.time}${s.zone === zone ? "" : ` ${s.zone}`}`;
}
