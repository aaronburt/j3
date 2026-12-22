import { describe, expect, it } from "vitest";
import { buildSchedule, defaultSchedule, describeSchedule, parseSchedule } from "./goalSchedule";

const zone = "Europe/London";

describe("goal schedules", () => {
  it("round-trips the presets", () => {
    for (const form of [
      { ...defaultSchedule, frequency: "daily" as const, time: "07:30" },
      { ...defaultSchedule, frequency: "weekdays" as const, time: "18:00" },
      { ...defaultSchedule, frequency: "weekly" as const, day: 5 },
      { ...defaultSchedule, frequency: "manual" as const },
    ]) {
      expect(parseSchedule(buildSchedule(form, zone), zone)).toEqual(form);
    }
  });

  it("keeps a schedule from another zone or shape as custom", () => {
    for (const raw of ["0 9 * * *", "*/15 * * * *", "CRON_TZ=Asia/Tokyo 0 9 * * 1"]) {
      const form = parseSchedule(raw, zone);
      expect(form.frequency).toBe("custom");
      expect(buildSchedule(form, zone)).toBe(raw);
    }
  });

  it("describes schedules", () => {
    expect(describeSchedule("", zone)).toBe("Only when you ask");
    expect(describeSchedule(`CRON_TZ=${zone} 5 9 * * 1`, zone)).toBe("Mondays at 09:05");
    expect(describeSchedule("0 9 * * *", zone)).toBe("Daily at 09:00 UTC");
    expect(describeSchedule("*/15 * * * *", zone)).toBe("*/15 * * * *");
  });
});
