import { describe, expect, it } from "vitest";
import type { GoalJSON, GoalNoteJSON } from "./api";
import { goalStatus, groupCheckins } from "./goalCheckins";

const note = (id: number, checkin_at: string | null, extra: Partial<GoalNoteJSON> = {}): GoalNoteJSON => ({
  id,
  note: `note ${id}`,
  summary: "",
  steps: [],
  checkin_at,
  created_at: `2026-12-23T09:0${id}:00Z`,
  ...extra,
});

const goal = (extra: Partial<GoalJSON>): GoalJSON => ({
  id: "g",
  title: "T",
  objective: "O",
  instructions: "",
  plan: [],
  schedule: "",
  status: "active",
  question: "",
  session_id: "s",
  next_check_at: null,
  resume_at: null,
  last_check_at: null,
  last_check_status: "ok",
  notes: [],
  ...extra,
});

describe("groupCheckins", () => {
  it("makes one item of a check-in, led by the entry with its summary", () => {
    const out = groupCheckins([
      note(1, "a", { steps: ["one"] }),
      note(2, "a", { steps: ["two"], summary: "Both found." }),
      note(3, null),
      note(4, "b"),
      note(5, "b"),
    ]);
    expect(out.map((c) => c.headline)).toEqual(["note 5", "note 3", "note 2"]);
    expect(out[0].earlier).toEqual(["note 4"]);
    expect(out[2]).toMatchObject({ summary: "Both found.", steps: ["one", "two"] });
  });
});

describe("goalStatus", () => {
  it("puts what needs the person first", () => {
    expect(goalStatus(goal({ question: "Which?", resume_at: "2999-01-01T00:00:00Z" }))).toEqual({ text: "Needs your answer", urgent: true });
    expect(goalStatus(goal({ resume_at: "2999-01-01T00:00:00Z" })).text).toMatch(/^Waiting until /);
    expect(goalStatus(goal({ resume_at: "2000-01-01T00:00:00Z" })).text).toBe("Checks in only when you ask");
    expect(goalStatus(goal({ status: "done" })).text).toBe("Done");
  });
});
