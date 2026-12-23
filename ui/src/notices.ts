import type { NoticeJSON, Page } from "./api";
import { displayTitle } from "./history";
import type { IconName } from "./icons";

/** One card in the notification panel. */
export type NoticeCard = {
  /** Every notice the card stands for, newest first. */
  ids: number[];
  icon: IconName;
  title: string;
  about: string;
  body: string;
  at: string;
  action?: { label: string; page: Page } | { label: string; sessionId: string };
  /** Following the action settles it. A question stays until it is answered. */
  settles: boolean;
};

function card(n: NoticeJSON): NoticeCard {
  const about = displayTitle({ title: n.title });
  const base = { ids: [n.id], icon: "check" as IconName, title: about, about: "", body: "", at: n.created_at, settles: true };
  const chat = (label: string) => (n.session_id ? { label, sessionId: n.session_id } : undefined);
  switch (n.kind) {
    case "question":
      return { ...base, icon: "target", title: "Jammy needs your answer", about, body: n.question ?? "", action: chat("Reply"), settles: false };
    case "goal_report":
      return { ...base, icon: "target", title: "Jammy checked in on a goal", about, action: chat("Open") };
    case "goal_failed":
      return { ...base, icon: "x", title: "A goal check-in failed", about, action: chat("Open") };
    case "report":
      return { ...base, title: `${about} has a report`, about: "Scheduled job", action: chat("Open") };
    case "job_failed":
      return { ...base, icon: "x", title: `${about} failed`, about: "Scheduled job", action: chat("Open") };
    case "reply":
      return { ...base, icon: "chat", title: "Your reply is ready", about, action: chat("Open") };
    case "reply_failed":
      return { ...base, icon: "x", title: "A reply did not finish", about, action: chat("Open") };
    case "sign_in":
      return {
        ...base,
        icon: "shield",
        title: "New sign-in",
        about,
        body: "If it wasn't you, change your password and log out everywhere.",
        action: { label: "Review", page: "settings" },
      };
    default:
      return base;
  }
}

/** The cards for the notices, newest first, with blocked sites folded into one. */
export function noticeCards(notices: NoticeJSON[]): NoticeCard[] {
  const blocked = notices.filter((n) => n.kind === "blocked");
  const cards: NoticeCard[] = [];
  for (const n of notices) {
    if (n.kind !== "blocked") {
      cards.push(card(n));
    } else if (n === blocked[0]) {
      cards.push({
        ids: blocked.map((b) => b.id),
        icon: "network",
        title: blocked.length === 1 ? "1 site blocked" : `${blocked.length} sites blocked`,
        about: "",
        body: blocked.map((b) => b.title).join(", "),
        at: n.created_at,
        action: { label: "Review", page: "network" },
        settles: true,
      });
    }
  }
  return cards;
}
