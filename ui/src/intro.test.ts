import { describe, expect, it } from "vitest";
import { fallbackStarters, introFor } from "./intro";

const greeting = { title: "What are we building?", highlight: "building" };
const custom = { enabled: true, title: "Welcome back", highlight: "back", starters: [{ icon: "📈", title: "Stock check", prompt: "How is it?" }] };

describe("introFor", () => {
  it("uses the personal intro when it is on", () => {
    expect(introFor(custom, greeting)).toEqual({ title: "Welcome back", highlight: "back", starters: custom.starters });
  });

  it("falls back to the time-of-day greeting", () => {
    const want = { ...greeting, starters: fallbackStarters };
    expect(introFor(null, greeting)).toEqual(want);
    expect(introFor({ ...custom, enabled: false }, greeting)).toEqual(want);
  });
});
