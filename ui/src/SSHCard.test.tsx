import { describe, expect, it } from "vitest";
import { approvalsOf } from "./SSHCard";

describe("approvalsOf", () => {
  it("keeps only explicit overrides", () => {
    expect(
      approvalsOf({
        enabled: true,
        hosts: [
          { name: "web1", approval: "auto" },
          { name: "db1", approval: "ask" },
          { name: "cache1", approval: "" },
          { name: "misc" },
        ],
      }),
    ).toEqual({ web1: "auto", db1: "ask" });
  });
  it("is empty when nothing is overridden", () => {
    expect(approvalsOf({ enabled: false, hosts: [] })).toEqual({});
  });
});
