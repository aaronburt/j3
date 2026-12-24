import { describe, expect, it } from "vitest";
import type { GoalJSON, GoalNoteJSON } from "./api";
import { goalDeadline, goalHeadline, goalNextCheck, goalStatus, groupCheckins } from "./goalCheckins";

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
  deadline: "",
  deadline_why: "",
  answer: "",
  answer_detail: "",
  answered_at: null,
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
    expect(goalStatus(goal({ resume_at: "2000-01-01T00:00:00Z" })).text).toBe("No regular check-ins");
    expect(goalStatus(goal({ status: "done" })).text).toBe("Done");
  });
});

describe("a goal's dates", () => {
  const now = new Date(2026, 11, 24, 9, 30);
  const at = (day: number, hour: number) => new Date(2026, 11, day, hour).toISOString();

  it("counts down to the deadline and says when it is over", () => {
    const left = (deadline: string, extra: Partial<GoalJSON> = {}) => goalDeadline(goal({ deadline, ...extra }), now);
    expect(left("2027-05-31", { deadline_why: "before summer" }).note).toBe("5 months left · before summer");
    expect(left("2027-01-01").note).toBe("8 days left");
    expect(left("2026-12-25").note).toBe("Tomorrow");
    expect(left("2026-12-24")).toMatchObject({ note: "Today", warn: false });
    expect(left("2026-12-23")).toMatchObject({ note: "1 day over", warn: true });
    expect(left("2026-12-23", { status: "done" }).note).toBe("");
    expect(left("none").value).toBe("None");
    expect(left("").value).toBe("Not set yet");
  });

  it("gives the earliest next check", () => {
    const daily = "CRON_TZ=UTC 0 9 * * *";
    expect(goalNextCheck(goal({ schedule: daily, resume_at: at(28, 9), next_check_at: at(25, 9) }), now).value).toMatch(/^Tomorrow, /);
    expect(goalNextCheck(goal({ resume_at: at(28, 9) }), now).note).toBe("In 4 days. No regular check-ins");
    expect(goalNextCheck(goal({ resume_at: at(24, 9) }), now).value).toBe("In a few minutes");
    expect(goalNextCheck(goal({}), now).value).toBe("When you ask");
    expect(goalNextCheck(goal({ question: "Which?", resume_at: at(28, 9) }), now).value).toBe("As soon as you answer");
    expect(goalNextCheck(goal({ status: "paused", next_check_at: at(28, 9) }), now).value).toBe("None while paused");
  });

  it("says what a waiting goal waits for", () => {
    const plan = [
      { text: "a", done: true, proof: "p" },
      { text: "b", done: false, waiting_on: "other" as const, blocked: "step 3" },
      { text: "c", done: false, waiting_on: "date" as const, blocked: "the January sales" },
    ];
    expect(goalHeadline(goal({ plan, resume_at: at(28, 9) }), now).text).toMatch(/^Waiting until .*28.*: the January sales$/);
    expect(goalHeadline(goal({ plan, question: "Which?" }), now)).toEqual({ text: "Needs your answer", urgent: true });
    expect(goalHeadline(goal({}), now).text).toBe("In progress");
  });
});
