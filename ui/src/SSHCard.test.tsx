import { describe, expect, it } from "vitest";
import { parsePort } from "./SSHCard";

describe("parsePort", () => {
  it("accepts empty as default", () => expect(parsePort("  ")).toBeUndefined());
  it("accepts valid ports", () => {
    expect(parsePort("22")).toBe(22);
    expect(parsePort("65535")).toBe(65535);
  });
  it("rejects invalid ports", () => {
    expect(parsePort("0")).toBeNull();
    expect(parsePort("70000")).toBeNull();
    expect(parsePort("2x")).toBeNull();
    expect(parsePort("-1")).toBeNull();
  });
});
