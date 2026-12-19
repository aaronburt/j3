import { useEffect, useId, useState, type MouseEvent } from "react";
import { ApiError, search, type Page, type SearchHitJSON, type Session } from "./api";
import { Icon, Jar, type IconName } from "./icons";
import { cx } from "./ui";

type DockProps = {
  page: Page;
  setPage: (p: Page) => void;
  historyOpen: boolean;
  toggleHistory: () => void;
  newChat: () => void;
  blocked: number;
  dark: boolean;
  toggleDark: () => void;
};

export function Dock({ page, setPage, historyOpen, toggleHistory, newChat, blocked, dark, toggleDark }: DockProps) {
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
      {item("memoryTab", "brain", "Brain and memory", "brain")}
      {item("mcpTab", "network", "Network and security", "network")}
      {item("jobsTab", "clock", "Scheduled jobs", "crons")}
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
};

export function HistoryPanel({ sessions, sessionId, pickSession, deleteSession }: HistoryPanelProps) {
  const [confirming, setConfirming] = useState("");
  return (
    <aside className="history" aria-label="Chat history">
      <div className="in">
        <div className="head">
          <h2>Your chats</h2>
          <span className="eyebrow">{sessions.length} chats</span>
        </div>
        <SessionSearch sessions={sessions} pickSession={pickSession} />
        <div className="convs">
          {sessions.length === 0 && <div className="px-2 py-3 text-[13px] text-muted">No chats yet.</div>}
          {sessions.length > 0 && <div className="eyebrow">Recent</div>}
          {sessions.map((s) => {
            const active = s.id === sessionId;
            return (
              <div key={s.id} className="history-entry">
                <button
                  type="button"
                  onClick={() => pickSession(s.id)}
                  aria-current={active ? "true" : undefined}
                  className={cx("conv", active && "active")}
                >
                  <span className="conv-label">
                    <span className="t">{s.title}</span>
                  </span>
                </button>
                {confirming === s.id ? (
                  <button
                    type="button"
                    className="conv-delete"
                    aria-label={`Confirm delete ${s.title}`}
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
                  <button type="button" className="conv-delete" aria-label={`Delete chat ${s.title}`} onClick={() => setConfirming(s.id)}>
                    ✕
                  </button>
                )}
              </div>
            );
          })}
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
