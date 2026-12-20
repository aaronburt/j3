import { describe, expect, it } from "vitest";
import { protectTokens, snapCaret, splitTokens } from "./secretTokens";

const T = "{{secret:KEY}}";

describe("secret tokens", () => {
  it("splits plain text and tokens", () => {
    expect(splitTokens(`use ${T} now`)).toEqual([
      { text: "use ", token: false },
      { text: T, token: true },
      { text: " now", token: false },
    ]);
  });
  it("backspace at the end removes the whole token", () => {
    const old = `a ${T}`;
    expect(protectTokens(old, old.slice(0, -1))).toEqual({ text: "a ", caret: 2 });
  });
  it("delete at the start removes the whole token", () => {
    const old = `${T} b`;
    expect(protectTokens(old, old.slice(1))).toEqual({ text: " b", caret: 0 });
  });
  it("typing inside a token lands after it", () => {
    const old = `${T}`;
    const next = old.slice(0, 5) + "x" + old.slice(5);
    expect(protectTokens(old, next)).toEqual({ text: `${T}x`, caret: T.length + 1 });
  });
  it("replacing a selection that clips a token removes it entirely", () => {
    const old = `hi ${T} yo`;
    const next = "hi " + "Z" + old.slice(8);
    expect(protectTokens(old, next).text).toBe("hi Z yo");
  });
  it("leaves edits away from tokens alone", () => {
    expect(protectTokens(`${T} ab`, `${T} abc`)).toEqual({ text: `${T} abc`, caret: T.length + 4 });
    expect(protectTokens(`ab ${T}`, `a ${T}`).text).toBe(`a ${T}`);
  });
  it("snaps a caret inside a token to the nearer edge", () => {
    expect(snapCaret(T, 3)).toBe(0);
    expect(snapCaret(T, T.length - 2)).toBe(T.length);
    expect(snapCaret(T, 0)).toBe(0);
  });
});
