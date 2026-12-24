import { describe, expect, it } from "vitest";
import { buildSchedule, defaultSchedule, describeSchedule, localSchedule, parseSchedule, setUserZone } from "./goalSchedule";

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

  it("uses the zone set for the user", () => {
    setUserZone("Asia/Tokyo");
    expect(buildSchedule({ ...defaultSchedule, frequency: "daily" })).toBe("CRON_TZ=Asia/Tokyo 0 9 * * *");
    expect(localSchedule("CRON_TZ=Asia/Tokyo 0 7 * * *")).toBe("0 7 * * *");
    expect(localSchedule("CRON_TZ=Europe/London 0 7 * * *")).toBe("CRON_TZ=Europe/London 0 7 * * *");
    setUserZone("");
  });

  it("describes schedules", () => {
    expect(describeSchedule("", zone)).toBe("No regular check-ins");
    expect(describeSchedule(`CRON_TZ=${zone} 5 9 * * 1`, zone)).toBe("Mondays at 09:05");
    expect(describeSchedule("0 9 * * *", zone)).toBe("Daily at 09:00 UTC");
    expect(describeSchedule("*/15 * * * *", zone)).toBe("*/15 * * * *");
    expect(describeSchedule(`CRON_TZ=${zone} 0 9 1 * *`, zone)).toBe("Monthly on the 1st at 09:00");
    expect(describeSchedule("30 8 12 * *", zone)).toBe("Monthly on the 12th at 08:30 UTC");
  });
});
