import { useEffect, useId, useMemo, useState, type MouseEvent, type ReactNode } from "react";
import { ApiError, search, type Page, type SearchHitJSON, type Session } from "./api";
import { Icon, Jar, type IconName } from "./icons";
import { displayTitle, groupSessions } from "./history";
import { settingsPages } from "./SettingsFrame";
import { cx } from "./ui";

type DockProps = {
  page: Page;
  setPage: (p: Page) => void;
  historyOpen: boolean;
  toggleHistory: () => void;
  newChat: () => void;
  approvals: number;
  questions: number;
  /** What the bell counts: waiting requests and undismissed news. */
  news: number;
  bellOpen: boolean;
  toggleBell: () => void;
};

export function Dock({ page, setPage, historyOpen, toggleHistory, newChat, approvals, questions, news, bellOpen, toggleBell }: DockProps) {
  const item = (id: string, icon: IconName, label: string, target: Page, current: boolean, badge = 0) => (
    <button id={id} type="button" className="dock-btn" title={label} aria-current={current ? "page" : undefined} onClick={() => setPage(target)}>
      <Icon name={icon} size={20} />
      <span className="lbl">{label}</span>
      {badge > 0 && <span className="dock-badge">{badge}</span>}
    </button>
  );

  return (
    <nav className="dock" aria-label="Jammy">
      <button className="home" id="homeBtn" type="button" aria-label="Jammy home" title="Home" onClick={() => setPage("home")}>
        <Jar />
        <span className="brand">Jammy</span>
      </button>
      <button
        id="histBtn"
        type="button"
        className="dock-btn"
        aria-label="Chat history"
        title="Chat history"
        aria-pressed={historyOpen}
        onClick={toggleHistory}
      >
        <Icon name="history" size={20} />
      </button>
      <button id="newBtn" type="button" className="dock-btn" aria-label="New chat" title="New chat" onClick={newChat}>
        <Icon name="plus" size={20} />
      </button>
      {/* The chats and pinned apps are listed beside Home. */}
      {item("homeTab", "home", "Home", "home", page === "home" || page === "chat" || page === "apps", approvals)}
      {item("goalsTab", "target", "Goals", "goals", page === "goals", questions)}
      <div className="spacer" />
      <button
        id="bellBtn"
        type="button"
        className="dock-btn"
        title="Notifications"
        aria-label={news > 0 ? `Notifications, ${news} new` : "Notifications"}
        aria-expanded={bellOpen}
        aria-controls="notifications"
        onClick={toggleBell}
      >
        <Icon name="bell" size={20} />
        <span className="lbl">Notifications</span>
        {news > 0 && <span className="dock-badge">{news > 99 ? "99+" : news}</span>}
      </button>
      {item("openSettings", "settings", "Settings", "settings", settingsPages.includes(page))}
    </nav>
  );
}

type HistoryPanelProps = {
  sessions: Session[];
  sessionId: string;
  pickSession: (id: string) => void;
  deleteSession: (id: string) => void;
  newChat: () => void;
  /** Chats listed somewhere else, such as a goal's own. */
  hidden: Set<string>;
  /** Under the chats. */
  footer?: ReactNode;
  /** The goals, on a wide screen. They trade places with the chats on the Goals page. */
  goals?: ReactNode;
  onGoals: boolean;
};

export function HistoryPanel({ sessions, sessionId, pickSession, deleteSession, newChat, hidden, footer, goals, onGoals }: HistoryPanelProps) {
  const [confirming, setConfirming] = useState("");
  const [filter, setFilter] = useState<"chats" | "cron">("chats");
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const { chats, subagents, cron } = useMemo(() => {
    const groups = groupSessions(sessions);
    return { ...groups, chats: groups.chats.filter((s) => !hidden.has(s.id)) };
  }, [sessions, hidden]);
  const view = filter === "cron" && cron.length > 0 ? "cron" : "chats";
  const activeParent = sessions.find((x) => x.id === sessionId)?.parentId;
  const toggle = (id: string) =>
    setExpanded((prev) => {
      const next = new Set(prev);
      if (!next.delete(id)) next.add(id);
      return next;
    });

  const row = (s: Session, extra?: { children?: Session[]; open?: boolean }) => {
    const active = s.id === sessionId;
    const kids = extra?.children ?? [];
    const label = displayTitle(s);
    return (
      <div key={s.id} className="history-entry">
        {kids.length > 0 && (
          <button
            type="button"
            className="conv-expand"
            aria-expanded={extra?.open}
            aria-label={`${extra?.open ? "Hide" : "Show"} ${kids.length} subagent${kids.length === 1 ? "" : "s"} for ${label}`}
            title={`${kids.length} subagent${kids.length === 1 ? "" : "s"}`}
            onClick={() => toggle(s.id)}
          >
            <Icon name={extra?.open ? "chevron" : "chevronRight"} size={14} />
            <span className="count">{kids.length}</span>
          </button>
        )}
        <button
          type="button"
          onClick={() => pickSession(s.id)}
          aria-current={active ? "true" : undefined}
          className={cx("conv", active && "active")}
        >
          <span className="conv-label">
            <span className="t">{label}</span>
            <span className="when">{s.meta.split(" · ")[0]}</span>
          </span>
        </button>
        {confirming === s.id ? (
          <button
            type="button"
            className="conv-delete"
            aria-label={`Confirm delete ${label}`}
            title="What Jammy did in this chat stays in Activity"
            onClick={() => {
              setConfirming("");
              deleteSession(s.id);
            }}
            onBlur={() => setConfirming("")}
            autoFocus
          >
            Delete?
          </button>
        ) : (
          <button type="button" className="conv-delete" aria-label={`Delete chat ${label}`} onClick={() => setConfirming(s.id)}>
            ✕
          </button>
        )}
      </div>
    );
  };

  return (
    <aside className="history" aria-label={goals && onGoals ? "Goals" : "Chats"}>
      <div className="in side-chats">
        <div className="head">
          <h2>Chats</h2>
          <button type="button" className="pbtn primary" onClick={newChat}>
            + New chat
          </button>
        </div>
        <SessionSearch sessions={sessions} pickSession={pickSession} />
        {cron.length > 0 && (
          <div className="chips" role="group" aria-label="Chat filter">
            <button type="button" className="chip" aria-pressed={view === "chats"} onClick={() => setFilter("chats")}>
              Chats
            </button>
            <button type="button" className="chip" aria-pressed={view === "cron"} onClick={() => setFilter("cron")}>
              Cron <span className="count">{cron.length}</span>
            </button>
          </div>
        )}
        <div className="convs">
          {view === "chats" && chats.length === 0 && <div className="px-2 py-3 text-[13px] text-muted">No chats yet.</div>}
          {view === "chats" &&
            chats.map((s) => {
              const kids = subagents.get(s.id) ?? [];
              const open = expanded.has(s.id) || activeParent === s.id;
              return (
                <div key={s.id} className="history-group">
                  {row(s, { children: kids, open })}
                  {open && kids.length > 0 && <div className="history-children">{kids.map((k) => row(k))}</div>}
                </div>
              );
            })}
          {view === "cron" && cron.map((s) => row(s))}
        </div>
        {footer}
      </div>
      {goals && <div className="in side-goals">{goals}</div>}
    </aside>
  );
}

export function SessionSearch({ sessions, pickSession }: { sessions: Session[]; pickSession: (id: string) => void }) {
  const inputId = useId();
  const [query, setQuery] = useState("");
  const [result, setResult] = useState<{ q: string; hits: SearchHitJSON[]; error: string } | null>(null);
  const q = query.trim();
  const loading = result?.q !== q;
  const hits = result?.hits ?? [];
  const error = result?.error ?? "";

  useEffect(() => {
    if (!q) return;
    let cancel = false;
    const timer = window.setTimeout(() => {
      search(q).then(
        (results) => {
          if (!cancel) setResult({ q, hits: results, error: "" });
        },
        (err: unknown) => {
          if (!cancel) setResult({ q, hits: [], error: err instanceof ApiError ? err.message : "Search failed." });
        },
      );
    }, 250);
    return () => {
      cancel = true;
      window.clearTimeout(timer);
    };
  }, [q]);

  return (
    <div className="relative">
      <label htmlFor={inputId} className="sr-only">
        Search messages
      </label>
      <input
        id={inputId}
        type="search"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        placeholder="Search messages"
        autoComplete="off"
        className="search"
      />
      {q && (
        <div className="search-results">
          {loading ? (
            <div className="search-note">Searching…</div>
          ) : (
            <>
              {hits.map((h) => (
                <button
                  key={`${h.session_id}-${h.message_id}`}
                  type="button"
                  className="search-opt"
                  onClick={() => {
                    pickSession(h.session_id);
                    setQuery("");
                  }}
                >
                  <span className="search-opt-title">{sessions.find((s) => s.id === h.session_id)?.title ?? h.session_id}</span>
                  <span className="search-opt-snippet">{h.snippet}</span>
                </button>
              ))}
              {hits.length === 0 && <div className="search-note">{error || "No chats match."}</div>}
            </>
          )}
        </div>
      )}
    </div>
  );
}

type TopbarProps = {
  title: ReactNode;
  chat?: boolean;
  onNavigate: (p: Page) => void;
  onLogout: () => void;
  onPalette: () => void;
};

export function Topbar({ title, chat, onNavigate, onLogout, onPalette }: TopbarProps) {
  const close = (e: MouseEvent<HTMLButtonElement>) => {
    e.currentTarget.closest("details")?.removeAttribute("open");
  };
  return (
    <div className="topbar">
      <div className="title" id={chat ? "chatTitle" : undefined}>
        {title}
      </div>
      <details className="chat-tools">
        <summary className="icon-btn" aria-label="Chat tools" title="Chat tools">
          <Icon name="more" size={20} />
        </summary>
        <div className="chat-tools-menu">
          <button
            type="button"
            onClick={(e) => {
              close(e);
              onPalette();
            }}
          >
            Command palette <span className="topbar-kbd">Ctrl/⌘ K</span>
          </button>
          <hr className="menu-nav" />
          <button
            className="menu-nav"
            type="button"
            onClick={(e) => {
              close(e);
              onNavigate("home");
            }}
          >
            Home
          </button>
          <button
            className="menu-nav"
            type="button"
            onClick={(e) => {
              close(e);
              onNavigate("chat");
            }}
          >
            Chats
          </button>
          <button
            className="menu-nav"
            type="button"
            onClick={(e) => {
              close(e);
              onNavigate("goals");
            }}
          >
            Goals
          </button>
          <button
            className="menu-nav"
            type="button"
            onClick={(e) => {
              close(e);
              onNavigate("settings");
            }}
          >
            Settings
          </button>
          <hr className="menu-nav" />
          <button
            type="button"
            onClick={(e) => {
              close(e);
              onLogout();
            }}
          >
            Log out
          </button>
        </div>
      </details>
    </div>
  );
}
