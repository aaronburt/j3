import type { UpdateJSON } from "./api";

/** What the Updates card says. */
export type UpdateView =
  | { kind: "off" | "source" | "unknown" | "current" }
  | { kind: "available"; latest: string }
  | { kind: "running"; to: string; step: number; goingBack: boolean }
  | { kind: "done"; to: string }
  | { kind: "failed"; message: string }
  | { kind: "server"; latest: string };

export const updateSteps = ["Download", "Back up your data", "Restart", "Check that it works"];

const stepOf = { preparing: 0, pulling: 0, backing_up: 1, restarting: 2, checking: 3, rolling_back: 2 };

/** A refusal is kept by the updater for good, so only a fresh one is shown. */
const refusalShownFor = 10 * 60;

export function running(data: UpdateJSON | null): boolean {
  return !!data?.status && data.status.phase !== "idle";
}

/**
 * watched is the start time of an update this page saw, which is what makes
 * "Updated" worth saying: after a reload the card just shows the new version.
 */
export function updateView(data: UpdateJSON, watched: number | null, now: number): UpdateView {
  const status = data.status;
  if (!data.enabled) return { kind: "off" };
  if (status && status.phase !== "idle") {
    return { kind: "running", to: status.to ?? data.latest ?? "", step: stepOf[status.phase], goingBack: status.phase === "rolling_back" };
  }
  const seen = !!status?.started_at && status.started_at === watched;
  if (status?.result === "updated" && seen) return { kind: "done", to: status.to ?? data.current };
  if (status?.result === "refused") {
    const fresh = seen || (!!data.newer && now - (status.finished_at ?? 0) < refusalShownFor);
    if (fresh) {
      // The updater has no code for this one refusal, only its sentence.
      if (status.message?.includes("changes docker-compose.yml")) return { kind: "server", latest: data.latest ?? "" };
      return { kind: "failed", message: status.message ?? "" };
    }
  }
  if ((status?.result === "rolled_back" || status?.result === "failed") && (seen || (!!data.newer && status.to === data.latest))) {
    return { kind: "failed", message: status.message ?? "" };
  }
  if (data.current === "dev") return { kind: "source" };
  if (data.newer && data.latest) return { kind: "available", latest: data.latest };
  return data.latest ? { kind: "current" } : { kind: "unknown" };
}

/** The updater's messages are sentences without a capital or a full stop. */
export function sentence(message: string): string {
  if (!message) return "";
  const text = message[0].toUpperCase() + message.slice(1);
  return /[.!?]$/.test(text) ? text : `${text}.`;
}
