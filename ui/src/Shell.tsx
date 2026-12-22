import { useEffect, useId, useMemo, useState, type MouseEvent } from "react";
import { ApiError, search, type AppJSON, type Page, type SearchHitJSON, type Session } from "./api";
import { Icon, Jar, type IconName } from "./icons";
import { displayTitle, groupSessions } from "./history";
import { cx } from "./ui";

type DockProps = {
  page: Page;
  setPage: (p: Page) => void;
  historyOpen: boolean;
  toggleHistory: () => void;
  newChat: () => void;
  blocked: number;
  approvals: number;
  questions: number;
  dark: boolean;
  toggleDark: () => void;
};

export function Dock({ page, setPage, historyOpen, toggleHistory, newChat, blocked, approvals, questions, dark, toggleDark }: DockProps) {
  const item = (id: string, icon: IconName, tip: string, target: Page) => (
    <button
      id={id}
      type="button"
      className="dock-btn"
      aria-label={tip}
      title={tip}
      aria-pressed={page === target}
      onClick={() => setPage(target)}
    >
      <Icon name={icon} size={20} />
      <span className="tip">{tip}</span>
      {target === "network" && blocked > 0 && <span className="dock-badge">{blocked}</span>}
      {target === "crons" && approvals > 0 && <span className="dock-badge">{approvals}</span>}
      {target === "goals" && questions > 0 && <span className="dock-badge">{questions}</span>}
    </button>
  );

  return (
    <nav className="dock" aria-label="Jammy">
      <button className="home" id="homeBtn" type="button" aria-label="New chat" title="New chat" onClick={newChat}>
        <Jar />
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
        <span className="tip">History</span>
      </button>
      {item("appsTab", "apps", "Apps", "apps")}
      {item("memoryTab", "brain", "Brain and memory", "brain")}
      {item("mcpTab", "network", "Network and security", "network")}
      {item("goalsTab", "target", "Goals", "goals")}
      {item("jobsTab", "clock", "Scheduled jobs", "crons")}
      {item("activityTab", "activity", "Activity", "activity")}
      <div className="spacer" />
      <button
        id="themeBtn"
        type="button"
        className="dock-btn"
        aria-label={`Theme: ${dark ? "dark" : "light"}`}
        title={`Theme: ${dark ? "dark" : "light"}`}
        onClick={toggleDark}
      >
        <Icon name="moon" size={20} />
        <span className="tip">{`Theme: ${dark ? "dark" : "light"}`}</span>
      </button>
      {item("openSettings", "settings", "Settings", "settings")}
    </nav>
  );
}

type HistoryPanelProps = {
  sessions: Session[];
  sessionId: string;
  pickSession: (id: string) => void;
  deleteSession: (id: string) => void;
  apps: AppJSON[];
  appId: string;
  openApp: (id: string) => void;
};

export function HistoryPanel({ sessions, sessionId, pickSession, deleteSession, apps, appId, openApp }: HistoryPanelProps) {
  const [confirming, setConfirming] = useState("");
  const [filter, setFilter] = useState<"chats" | "cron">("chats");
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const { chats, subagents, cron } = useMemo(() => groupSessions(sessions), [sessions]);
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
    <aside className="history" aria-label="Chat history">
      <div className="in">
        <div className="head">
          <h2>Your chats</h2>
          <span className="eyebrow">{chats.length} chats</span>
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
          {apps.length > 0 && (
            <div className="pinned-apps">
              <div className="eyebrow">Pinned apps</div>
              {apps.map((a) => (
                <div key={a.id} className="history-entry">
                  <button
                    type="button"
                    onClick={() => openApp(a.id)}
                    aria-current={a.id === appId ? "true" : undefined}
                    className={cx("conv", a.id === appId && "active")}
                  >
                    <Icon name="apps" size={14} />
                    <span className="conv-label">
                      <span className="t">{a.name}</span>
                    </span>
                  </button>
                </div>
              ))}
            </div>
          )}
          {view === "chats" && chats.length === 0 && <div className="px-2 py-3 text-[13px] text-muted">No chats yet.</div>}
          {view === "chats" && chats.length > 0 && <div className="eyebrow">Recent</div>}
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
          {view === "cron" && <div className="eyebrow">Cron runs</div>}
          {view === "cron" && cron.map((s) => row(s))}
        </div>
      </div>
    </aside>
  );
}

export function SessionSearch({ sessions, pickSession }: { sessions: Session[]; pickSession: (id: string) => void }) {
  const inputId = useId();
  const [query, setQuery] = useState("");
  const [hits, setHits] = useState<SearchHitJSON[]>([]);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const q = query.trim();

  useEffect(() => {
    if (!q) {
      setHits([]);
      setError("");
      setLoading(false);
      return;
    }
    setLoading(true);
    let cancel = false;
    const timer = window.setTimeout(() => {
      search(q).then(
        (results) => {
          if (!cancel) {
            setHits(results);
            setError("");
            setLoading(false);
          }
        },
        (err: unknown) => {
          if (!cancel) {
            setHits([]);
            setError(err instanceof ApiError ? err.message : "Search failed.");
            setLoading(false);
          }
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
        Search chats
      </label>
      <input
        id={inputId}
        type="search"
        value={query}
        onChange={(e) => setQuery(e.target.value)}
        placeholder="Search chats"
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
  title: string;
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
              onNavigate("apps");
            }}
          >
            Apps
          </button>
          <button
            className="menu-nav"
            type="button"
            onClick={(e) => {
              close(e);
              onNavigate("brain");
            }}
          >
            Brain and memory
          </button>
          <button
            className="menu-nav"
            type="button"
            onClick={(e) => {
              close(e);
              onNavigate("network");
            }}
          >
            Network and security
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
              onNavigate("crons");
            }}
          >
            Scheduled jobs
          </button>
          <button
            className="menu-nav"
            type="button"
            onClick={(e) => {
              close(e);
              onNavigate("activity");
            }}
          >
            Activity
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
