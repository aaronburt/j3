import { useEffect, useMemo, useRef, useState, type MouseEvent, type ReactNode } from "react";
import type { Page } from "./api";
import { Icon, type IconName } from "./icons";
import { cx } from "./ui";

type PaletteSession = { id: string; title: string; meta?: string };

type Props = {
  sessions: PaletteSession[];
  onClose: () => void;
  onPickSession: (id: string) => void;
  onNewChat: () => void;
  onNavigate: (p: Page) => void;
  onToggleHistory: () => void;
  onToggleTheme: () => void;
  onLogout: () => void;
};

type Entry = {
  key: string;
  section: string;
  label: string;
  hint?: string;
  icon: IconName;
  danger?: boolean;
  action: () => void;
};

export function CommandPalette({ sessions, onClose, onPickSession, onNewChat, onNavigate, onToggleHistory, onToggleTheme, onLogout }: Props) {
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLDivElement>(null);
  const restore = useRef<HTMLElement | null>(null);

  useEffect(() => {
    restore.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    inputRef.current?.focus();
    return () => restore.current?.focus();
  }, []);

  const entries = useMemo<Entry[]>(() => {
    const commands: Entry[] = [
      { key: "cmd-new", section: "Actions", label: "New chat", hint: "Start a fresh chat", icon: "plus", action: onNewChat },
      { key: "cmd-history", section: "Actions", label: "Toggle chat history", hint: "Show or hide the history panel", icon: "history", action: onToggleHistory },
      { key: "cmd-theme", section: "Actions", label: "Toggle theme", hint: "Switch between dark and light", icon: "moon", action: onToggleTheme },
      { key: "cmd-apps", section: "Pages", label: "Apps", hint: "Pinned trackers, planners and dashboards", icon: "apps", action: () => onNavigate("apps") },
      { key: "cmd-brain", section: "Pages", label: "Brain and memory", hint: "SOUL, memory and skills", icon: "brain", action: () => onNavigate("brain") },
      { key: "cmd-network", section: "Pages", label: "Network and security", hint: "Egress allowlist and audit", icon: "network", action: () => onNavigate("network") },
      { key: "cmd-goals", section: "Pages", label: "Goals", hint: "Saved goals, plans and check-ins", icon: "target", action: () => onNavigate("goals") },
      { key: "cmd-crons", section: "Pages", label: "Scheduled jobs", hint: "Cron jobs and runs", icon: "clock", action: () => onNavigate("crons") },
      { key: "cmd-activity", section: "Pages", label: "Activity", hint: "Everything Jammy did", icon: "activity", action: () => onNavigate("activity") },
      { key: "cmd-settings", section: "Pages", label: "Settings", hint: "Providers, models and approvals", icon: "settings", action: () => onNavigate("settings") },
      { key: "cmd-logout", section: "Account", label: "Log out", icon: "logout", danger: true, action: onLogout },
    ];
    const chats: Entry[] = sessions.map((s) => ({
      key: `chat-${s.id}`,
      section: "Chats",
      label: s.title || "Untitled chat",
      hint: s.meta,
      icon: "chat",
      action: () => onPickSession(s.id),
    }));
    const q = query.trim().toLowerCase();
    if (!q) return [...commands, ...chats.slice(0, 12)];
    const matches = (entry: Entry) => `${entry.label} ${entry.hint ?? ""}`.toLowerCase().includes(q);
    return [...commands.filter(matches), ...chats.filter(matches).slice(0, 30)];
  }, [query, sessions, onNewChat, onToggleHistory, onToggleTheme, onNavigate, onPickSession, onLogout]);

  useEffect(() => {
    const el = listRef.current?.querySelector<HTMLElement>(".palette-item.active");
    el?.scrollIntoView({ block: "nearest" });
  }, [active]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        onClose();
      } else if (e.key === "ArrowDown") {
        e.preventDefault();
        setActive((i) => (entries.length === 0 ? 0 : (i + 1) % entries.length));
      } else if (e.key === "ArrowUp") {
        e.preventDefault();
        setActive((i) => (entries.length === 0 ? 0 : (i - 1 + entries.length) % entries.length));
      } else if (e.key === "Enter") {
        const entry = entries[active];
        if (entry) {
          e.preventDefault();
          entry.action();
          onClose();
        }
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [entries, active, onClose]);

  const closeOnBackdrop = (e: MouseEvent<HTMLDivElement>) => {
    if (e.target === e.currentTarget) onClose();
  };

  const rows: ReactNode[] = [];
  let section = "";
  entries.forEach((entry, idx) => {
    if (entry.section !== section) {
      section = entry.section;
      rows.push(
        <div className="palette-section eyebrow" key={`section-${section}`}>
          {section}
        </div>,
      );
    }
    rows.push(
      <button
        key={entry.key}
        type="button"
        role="option"
        aria-selected={idx === active}
        className={cx("palette-item", idx === active && "active", entry.danger && "danger")}
        onMouseEnter={() => setActive(idx)}
        onClick={() => {
          entry.action();
          onClose();
        }}
      >
        <span className="palette-icon">
          <Icon name={entry.icon} size={16} />
        </span>
        <span className="palette-text">
          <span className="palette-label">{entry.label}</span>
          {entry.hint && <span className="palette-hint">{entry.hint}</span>}
        </span>
      </button>,
    );
  });

  return (
    <div className="palette-layer" onMouseDown={closeOnBackdrop}>
      <div className="palette" role="dialog" aria-modal="true" aria-label="Command palette">
        <div className="palette-search">
          <Icon name="search" size={18} />
          <input
            ref={inputRef}
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              setActive(0);
            }}
            placeholder="Search commands and chats…"
            aria-label="Search commands and chats"
            autoComplete="off"
          />
          <span className="palette-kbd">Esc</span>
        </div>
        <div className="palette-list" role="listbox" aria-label="Commands and chats" ref={listRef}>
          {entries.length === 0 ? <div className="palette-empty">No matching commands or chats.</div> : rows}
        </div>
        <div className="palette-foot">
          <span>
            <span className="palette-kbd">↑</span>
            <span className="palette-kbd">↓</span> navigate
          </span>
          <span>
            <span className="palette-kbd">↵</span> select
          </span>
          <span>
            <span className="palette-kbd">Esc</span> close
          </span>
        </div>
      </div>
    </div>
  );
}
