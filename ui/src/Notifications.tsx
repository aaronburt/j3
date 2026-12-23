import { useEffect, useRef, useState } from "react";
import { ApiError, dismissNotice, dismissNotices, type ApprovalJSON, type NoticeJSON, type Page, type Session } from "./api";
import { ApprovalRequest, approvalTitle, type Decide } from "./ApprovalRequest";
import { displayTitle } from "./history";
import { Icon } from "./icons";
import { noticeCards, type NoticeCard } from "./notices";
import { fullTime, relativeTime } from "./time";

type Props = {
  approvals: ApprovalJSON[];
  onDecide: Decide;
  refreshApprovals: () => void;
  notices: NoticeJSON[];
  refreshNotices: () => void;
  sessions: Session[];
  onOpenChat: (sessionId: string) => void;
  onNavigate: (page: Page) => void;
  onClose: () => void;
};

/** What the bell opens: requests that wait for an answer, then news that can be dismissed. */
export function Notifications({ approvals, onDecide, refreshApprovals, notices, refreshNotices, sessions, onOpenChat, onNavigate, onClose }: Props) {
  const [error, setError] = useState("");
  const panel = useRef<HTMLElement>(null);
  const cards = noticeCards(notices);

  useEffect(() => {
    panel.current?.focus();
  }, []);

  useEffect(() => {
    const onPointerDown = (e: PointerEvent) => {
      // The bell itself closes the panel by toggling it.
      if (e.target instanceof Element && !panel.current?.contains(e.target) && !e.target.closest("#bellBtn")) onClose();
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
    };
  }, [onClose]);

  const settle = (work: Promise<unknown>) => {
    setError("");
    work
      .catch((err: unknown) => {
        // Already dismissed on another device, or replaced by a newer one.
        if (err instanceof ApiError && err.status === 404) return;
        setError(err instanceof ApiError ? err.message : "Could not dismiss that.");
      })
      .finally(refreshNotices);
  };
  const dismiss = (card: NoticeCard) => settle(Promise.all(card.ids.map((id) => dismissNotice(id))));

  const follow = (card: NoticeCard) => {
    if (!card.action) return;
    if (card.settles) dismiss(card);
    if ("page" in card.action) onNavigate(card.action.page);
    else onOpenChat(card.action.sessionId);
    onClose();
  };
  const openChat = (id: string) => {
    onOpenChat(id);
    onClose();
  };
  const canFollow = (card: NoticeCard) => {
    const action = card.action;
    return action !== undefined && ("page" in action || sessions.some((s) => s.id === action.sessionId));
  };

  return (
    <aside ref={panel} id="notifications" className="notices" aria-label="Notifications" tabIndex={-1}>
      <header className="notices-head">
        <h2>Notifications</h2>
        {notices.length > 0 && (
          <button type="button" className="pbtn text" onClick={() => settle(dismissNotices(Math.max(...notices.map((n) => n.id))))}>
            Dismiss all
          </button>
        )}
        <button type="button" className="round-btn" aria-label="Close notifications" title="Close" onClick={onClose}>
          <Icon name="x" size={18} />
        </button>
      </header>
      {error && (
        <div role="alert" className="screen-error">
          {error}
        </div>
      )}
      {approvals.map((a) => (
        <section key={a.id} className="notice">
          <div className="notice-head">
            <Icon name="terminal" size={18} />
            <div className="notice-text">
              <b>{approvalTitle(a)}</b>
              <span>{displayTitle(a)} · waiting for you</span>
            </div>
          </div>
          <ApprovalRequest approval={a} onDecide={onDecide} onOpenChat={openChat} refresh={refreshApprovals} />
        </section>
      ))}
      {cards.map((card) => (
        <section key={card.ids[0]} className="notice">
          <div className="notice-head">
            <Icon name={card.icon} size={18} />
            <div className="notice-text">
              <b>{card.title}</b>
              <span>
                {card.about && `${card.about} · `}
                <time dateTime={card.at} title={fullTime(card.at)}>
                  {relativeTime(card.at) || "now"}
                </time>
              </span>
            </div>
            <button type="button" className="round-btn" aria-label={`Dismiss: ${card.title}`} title="Dismiss" onClick={() => dismiss(card)}>
              <Icon name="x" size={16} />
            </button>
          </div>
          {card.body && <div className="notice-body">{card.body}</div>}
          {canFollow(card) && (
            <div className="notice-actions">
              <button type="button" className="pbtn" onClick={() => follow(card)}>
                {card.action?.label}
              </button>
            </div>
          )}
        </section>
      ))}
      {approvals.length + cards.length === 0 && <p className="notices-empty">Nothing new.</p>}
      <footer>
        <button
          type="button"
          className="pbtn text"
          onClick={() => {
            onNavigate("activity");
            onClose();
          }}
        >
          All activity
        </button>
      </footer>
    </aside>
  );
}
