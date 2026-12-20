import { describe, expect, it } from "vitest";
import { displayTitle, groupSessions, sessionKind } from "./history";

const s = (id: string, title: string, parentId?: string) => ({ id, title, meta: "", snippet: "", parentId });

describe("groupSessions", () => {
  it("nests subagents under their parent and splits out cron runs", () => {
    const g = groupSessions([s("a", "Chat"), s("b", "[subagent] dig", "a"), s("c", "[cron] nightly"), s("d", "[subagent] orphan"), s("e", "[subagent] gone", "zzz")]);
    expect(g.chats.map((x) => x.id)).toEqual(["a", "d", "e"]);
    expect(g.subagents.get("a")?.map((x) => x.id)).toEqual(["b"]);
    expect(g.cron.map((x) => x.id)).toEqual(["c"]);
  });
  it("strips prefixes for display", () => {
    expect(sessionKind(s("x", "[cron] job"))).toBe("cron");
    expect(displayTitle(s("x", "[cron] job"))).toBe("job");
    expect(displayTitle(s("x", "[subagent]"))).toBe("Subagent");
    expect(displayTitle(s("x", "Plain"))).toBe("Plain");
  });
});
