import { describe, expect, it } from "vitest";
import type { IntroJSON } from "./api";
import { fallbackSuggestions, introFor } from "./intro";

const greeting = { title: "What are we building?", highlight: "building" };
const custom: IntroJSON = { enabled: true, title: "Welcome back", highlight: "back", suggestions: [{ kind: "chat", title: "Stock check", session_id: "s1" }] };

describe("introFor", () => {
  it("uses the personal intro when it is on", () => {
    expect(introFor(custom, greeting)).toEqual({ title: "Welcome back", highlight: "back", suggestions: custom.suggestions });
  });

  it("falls back to the time-of-day greeting", () => {
    const want = { ...greeting, suggestions: fallbackSuggestions };
    expect(introFor(null, greeting)).toEqual(want);
    expect(introFor({ ...custom, enabled: false }, greeting)).toEqual(want);
  });
});
