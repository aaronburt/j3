import { describe, expect, it } from "vitest";
import type { NoticeJSON } from "./api";
import { noticeCards } from "./notices";

const notice = (id: number, kind: string, extra: Partial<NoticeJSON> = {}): NoticeJSON => ({
  id,
  kind,
  title: `t${id}`,
  session_id: "",
  created_at: "2026-12-23T08:00:00Z",
  ...extra,
});

describe("noticeCards", () => {
  it("folds blocked sites into one card where the newest was", () => {
    const cards = noticeCards([notice(5, "report"), notice(4, "blocked"), notice(3, "job_failed"), notice(2, "blocked")]);
    expect(cards.map((c) => c.ids)).toEqual([[5], [4, 2], [3]]);
    expect(cards[1]).toMatchObject({ title: "2 sites blocked", body: "t4, t2", action: { page: "network" } });
  });

  it("keeps a question until it is answered", () => {
    const [card] = noticeCards([notice(1, "question", { title: "Garden", question: "Which days?", session_id: "s" })]);
    expect(card).toMatchObject({ about: "Garden", body: "Which days?", action: { label: "Reply", sessionId: "s" }, settles: false });
  });

  it("offers no chat when there is none, and shows kinds it does not know", () => {
    expect(noticeCards([notice(1, "report")])[0].action).toBeUndefined();
    expect(noticeCards([notice(1, "something_new")])[0].title).toBe("t1");
  });
});
