import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clockTime, fullTime, relativeTime } from "./time";

describe("relativeTime", () => {
  const now = new Date("2026-06-15T12:00:00Z");
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(now);
  });
  afterEach(() => vi.useRealTimers());

  const ago = (ms: number) => new Date(now.getTime() - ms).toISOString();
  const minute = 60_000;

  it("formats recent times", () => {
    expect(relativeTime(ago(10_000))).toBe("now");
    expect(relativeTime(ago(5 * minute))).toBe("5 min ago");
    expect(relativeTime(ago(3 * 60 * minute))).toBe("3 hr ago");
    expect(relativeTime(ago(25 * 60 * minute))).toBe("yesterday");
    expect(relativeTime(ago(3 * 24 * 60 * minute))).toBe("3 days ago");
  });

  it("treats future times as now", () => {
    expect(relativeTime(new Date(now.getTime() + 5 * minute).toISOString())).toBe("now");
  });

  it("returns an empty string for invalid input", () => {
    expect(relativeTime("not a date")).toBe("");
    expect(relativeTime("")).toBe("");
  });
});

describe("clockTime", () => {
  const now = new Date("2026-06-15T12:00:00");
  it("omits the date for today and keeps it otherwise", () => {
    expect(clockTime("2026-06-15T09:05:00", now)).not.toContain(",");
    expect(clockTime("2026-06-14T09:05:00", now)).toContain(",");
  });
  it("returns an empty string for invalid input", () => {
    expect(clockTime("", now)).toBe("");
    expect(fullTime("nope")).toBe("");
  });
});
