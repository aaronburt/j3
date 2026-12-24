import { describe, expect, it } from "vitest";
import type { UpdateJSON, UpdateStatusJSON } from "./api";
import { sentence, updateView } from "./updates";

const on = (status: UpdateStatusJSON, more: Partial<UpdateJSON> = {}): UpdateJSON => ({
  current: "1.41",
  enabled: true,
  latest: "1.42",
  newer: true,
  status,
  ...more,
});

describe("updateView", () => {
  it("offers a newer release", () => {
    expect(updateView(on({ phase: "idle" }), null, 0)).toEqual({ kind: "available", latest: "1.42" });
    expect(updateView(on({ phase: "idle" }, { newer: false }), null, 0).kind).toBe("current");
    expect(updateView(on({ phase: "idle" }, { newer: false, latest: undefined }), null, 0).kind).toBe("unknown");
    expect(updateView({ current: "1.41", enabled: false }, null, 0).kind).toBe("off");
    expect(updateView(on({ phase: "idle" }, { current: "dev", newer: false }), null, 0).kind).toBe("source");
  });

  it("follows a running update", () => {
    expect(updateView(on({ phase: "backing_up", to: "1.42" }), null, 0)).toEqual({ kind: "running", to: "1.42", step: 1, goingBack: false });
    expect(updateView(on({ phase: "rolling_back" }), null, 0)).toMatchObject({ goingBack: true });
  });

  it("says Updated only to the page that watched", () => {
    const data = on({ phase: "idle", result: "updated", to: "1.42", started_at: 5 }, { current: "1.42", latest: "1.42", newer: false });
    expect(updateView(data, 5, 9)).toEqual({ kind: "done", to: "1.42" });
    expect(updateView(data, null, 9).kind).toBe("current");
  });

  it("keeps a rollback on show while that release is still the newest", () => {
    const data = on({ phase: "idle", result: "rolled_back", message: "Jammy did not start", to: "1.42", started_at: 5 });
    expect(updateView(data, null, 9999).kind).toBe("failed");
    expect(updateView({ ...data, latest: "1.43" }, null, 9999).kind).toBe("available");
  });

  it("shows a refusal for a while, with its own card for a new compose file", () => {
    const data = on({ phase: "idle", result: "refused", message: "release 1.42 also changes docker-compose.yml, so update on the server", started_at: 5, finished_at: 100 });
    expect(updateView(data, null, 200)).toEqual({ kind: "server", latest: "1.42" });
    expect(updateView(data, null, 5000).kind).toBe("available");
    expect(updateView(data, 5, 5000).kind).toBe("server");
  });

  it("writes messages as sentences", () => {
    expect(sentence("release 1.42 is late")).toBe("Release 1.42 is late.");
    expect(sentence("Done.")).toBe("Done.");
  });
});
