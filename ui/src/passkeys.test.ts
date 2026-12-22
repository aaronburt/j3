import { describe, expect, it } from "vitest";
import { fromBase64url, toBase64url } from "./passkeys";

describe("base64url", () => {
  it("round trips bytes that need the URL alphabet and no padding", () => {
    const bytes = new Uint8Array([0xfb, 0xff, 0xfe, 0x00, 0x01]);
    const text = toBase64url(bytes.buffer);
    expect(text).toBe("-__-AAE");
    expect(new Uint8Array(fromBase64url(text))).toEqual(bytes);
  });
});
