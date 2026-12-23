import { describe, expect, it } from "vitest";
import { appBridgeValue, appHeight, createSaver, maxAppStateBytes } from "./appBridge";

describe("appBridgeValue", () => {
  it("ignores anything that is not a save request", () => {
    for (const data of [null, "jammyState", 1, {}, { jammyFrameHeight: 4 }]) expect(appBridgeValue(data)).toBeNull();
  });
  it("accepts JSON values and rejects others", () => {
    expect(appBridgeValue({ jammyState: { done: ["a"] } })).toEqual({ state: { done: ["a"] } });
    expect(appBridgeValue({ jammyState: null })).toEqual({ state: null });
    expect(appBridgeValue({ jammyState: undefined })?.error).toBeTruthy();
    expect(appBridgeValue({ jammyState: 1n })?.error).toBeTruthy();
    expect(appBridgeValue({ jammyState: "x".repeat(maxAppStateBytes) })?.error).toBeTruthy();
  });
});

describe("createSaver", () => {
  it("sends one at a time and keeps only the newest waiting value", async () => {
    const sent: unknown[] = [];
    const release: (() => void)[] = [];
    const save = createSaver(
      (state) => {
        sent.push(state);
        return new Promise<void>((resolve) => release.push(resolve));
      },
      () => {},
    );
    save(1);
    save(2);
    save(3);
    expect(sent).toEqual([1]);
    release[0]();
    await new Promise((r) => setTimeout(r, 0));
    expect(sent).toEqual([1, 3]);
  });
});

describe("card apps", () => {
  it("reads the revision a save is based on", () => {
    expect(appBridgeValue({ jammyState: 1, jammyRev: 4 })).toEqual({ state: 1, rev: 4 });
    expect(appBridgeValue({ jammyState: 1, jammyRev: "4" })).toEqual({ state: 1, rev: undefined });
  });

  it("takes only a sensible height from the page", () => {
    expect(appHeight({ jammyHeight: 120.4 })).toBe(121);
    for (const data of [null, "x", {}, { jammyHeight: -1 }, { jammyHeight: "300" }, { jammyHeight: Infinity }]) expect(appHeight(data)).toBeNull();
  });
});
