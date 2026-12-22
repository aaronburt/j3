import { describe as suite, expect, it } from "vitest";
import { collapseNetwork, dayLabel, describe, groupByDay, hostList } from "./activity";
import type { ActivityEntry } from "./api";

const net = (id: string, host: string, status: "allowed" | "blocked" = "allowed", at = "2026-12-22T10:00:00"): ActivityEntry => ({
  id,
  type: "network",
  created_at: at,
  summary: `CONNECT ${host}`,
  status,
});

const tool: ActivityEntry = { id: "m1.0", type: "tool", tool: "shell_exec", created_at: "2026-12-22T10:00:00", summary: "ls", status: "ok" };

suite("activity", () => {
  it("folds adjacent requests with the same outcome", () => {
    const items = collapseNetwork([net("n5", "a.com"), net("n4", "b.com"), net("n3", "c.com", "blocked"), tool, net("n2", "d.com")]);
    expect(items.map((i) => (i.kind === "network" ? i.entries.length : "tool"))).toEqual([2, 1, "tool", 1]);
  });

  it("does not fold across days", () => {
    const items = collapseNetwork([net("n2", "a.com"), net("n1", "a.com", "allowed", "2026-12-21T10:00:00")]);
    expect(items).toHaveLength(2);
  });

  it("lists distinct hosts", () => {
    expect(hostList([net("1", "a.com"), net("2", "a.com"), net("3", "b.com")])).toBe("a.com, b.com");
    expect(hostList([net("1", "a.com"), net("2", "b.com"), net("3", "c.com"), net("4", "d.com")], 2)).toBe("a.com, b.com and 2 more");
  });

  it("labels days relative to now", () => {
    const now = new Date("2026-12-22T12:00:00");
    expect(dayLabel("2026-12-22T00:05:00", now)).toBe("Today");
    expect(dayLabel("2026-12-21T23:55:00", now)).toBe("Yesterday");
    expect(groupByDay(collapseNetwork([tool, net("n1", "a.com", "allowed", "2026-12-21T10:00:00")]), now).map((d) => d.day)).toEqual([
      "Today",
      "Yesterday",
    ]);
  });

  it("names known and unknown tools", () => {
    expect(describe(tool).title).toBe("Ran a command");
    expect(describe({ ...tool, tool: "github_create_issue" }).title).toBe("Used github_create_issue");
  });
});
