import { useEffect, useRef, useState, type ReactNode } from "react";
import { ApiError, search, type Page, type SearchHitJSON, type Session } from "./api";
import { Icon, Logo, type IconName } from "./icons";
import { Card, IconButton, cx, inputClass } from "./ui";

export const navItems: { page: Page; label: string; icon: IconName }[] = [
  { page: "chat", label: "Chat", icon: "chat" },
  { page: "brain", label: "Brain", icon: "brain" },
  { page: "network", label: "Network", icon: "network" },
  { page: "crons", label: "Crons", icon: "clock" },
];

const mobileItems: { page: Page; label: string; icon: IconName }[] = [
  { page: "chat", label: "Chat", icon: "chat" },
  { page: "sessions", label: "History", icon: "history" },
  { page: "brain", label: "Brain", icon: "brain" },
  { page: "network", label: "Network", icon: "network" },
  { page: "crons", label: "Crons", icon: "clock" },
  { page: "settings", label: "Settings", icon: "settings" },
];

type SidebarProps = {
  page: Page;
  setPage: (p: Page) => void;
  sessions: Session[];
  sessionId: string;
  pickSession: (id: string) => void;
  newChat: () => void;
  user: string;
  blocked: number;
  dark: boolean;
  toggleDark: () => void;
  logout: () => void;
};

export function Sidebar(p: SidebarProps) {
  const [menu, setMenu] = useState(false);
  const box = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!menu) return;
    const close = (e: MouseEvent) => {
      if (!box.current?.contains(e.target as Node)) setMenu(false);
    };
    document.addEventListener("mousedown", close);
    return () => document.removeEventListener("mousedown", close);
  }, [menu]);

  return (
    <aside className="hidden w-68 shrink-0 flex-col gap-3.5 border-r border-line bg-panel p-4 md:flex">
      <div className="flex items-center gap-2.5">
        <Logo />
        <div className="text-lg font-bold tracking-tight">Jammy</div>
      </div>
      <nav aria-label="Main" className="flex flex-col gap-0.5">
        {navItems.map((n) => (
          <button
            key={n.page}
            type="button"
            aria-current={p.page === n.page}
            onClick={() => p.setPage(n.page)}
            className={cx(
              "flex w-full items-center gap-2.5 rounded-[10px] border-0 px-3 py-2 text-left hover:bg-soft",
              p.page === n.page ? "bg-soft font-semibold text-accent" : "bg-transparent text-muted",
            )}
          >
            <Icon name={n.icon} />
            <span>{n.label}</span>
            {n.page === "network" && p.blocked > 0 && <span className="ml-auto text-[11px]">{p.blocked}</span>}
          </button>
        ))}
      </nav>
      <div className="h-px bg-line" />
      <IconButton icon="plus" label="New session" tone="primary" wide className="w-full" onClick={p.newChat} />
      <div className="text-[11px] font-bold uppercase tracking-wider text-muted">Sessions</div>
      <div className="flex min-h-0 flex-1 flex-col gap-0.5 overflow-auto">
        {p.sessions.map((s) => (
          <button
            key={s.id}
            type="button"
            onClick={() => p.pickSession(s.id)}
            className={cx(
              "block w-full rounded-lg border-0 px-2.5 py-2 text-left hover:bg-soft",
              p.page === "chat" && p.sessionId === s.id ? "bg-surface shadow-[0_0_0_1px_var(--line)]" : "bg-transparent",
            )}
          >
            <div className="truncate font-semibold">{s.title}</div>
            <div className="text-xs text-muted">{s.meta}</div>
          </button>
        ))}
      </div>
      <div ref={box} className="relative">
        {menu && (
          <Card className="absolute inset-x-0 bottom-[calc(100%+8px)] flex flex-col gap-0.5 p-1.5 shadow-lg">
            <div role="menu" aria-label="User menu" className="flex flex-col gap-0.5">
              <MenuItem
                icon="settings"
                label="Settings"
                onClick={() => {
                  p.setPage("settings");
                  setMenu(false);
                }}
              />
              <MenuItem icon="moon" label="Dark mode" onClick={p.toggleDark} role="menuitemcheckbox" checked={p.dark}>
                <span className={cx("ml-auto flex h-6 w-10 rounded-full p-[3px]", p.dark ? "justify-end bg-accent" : "bg-line")}>
                  <i className="block size-[18px] rounded-full bg-white" />
                </span>
              </MenuItem>
              <div className="mx-1.5 my-1 h-px bg-line" />
              <MenuItem icon="logout" label="Log out" danger onClick={p.logout} />
            </div>
          </Card>
        )}
        <Card className="flex items-center gap-2.5 py-2 pl-2.5 pr-2">
          <div
            aria-hidden="true"
            className="flex size-[34px] items-center justify-center rounded-full bg-accent font-bold text-on"
          >
            {p.user.slice(0, 1)}
          </div>
          <div className="min-w-0 flex-1">
            <div className="font-semibold leading-tight">{p.user}</div>
            <div className="text-[11px] text-muted">4 containers up</div>
          </div>
          <button
            type="button"
            aria-label="User settings"
            title="User settings"
            aria-haspopup="menu"
            aria-expanded={menu}
            onClick={() => setMenu(!menu)}
            className="flex size-9 items-center justify-center rounded-[10px] border-0 bg-transparent text-muted hover:bg-soft"
          >
            <Icon name="settings" size={20} />
          </button>
        </Card>
      </div>
    </aside>
  );
}

function MenuItem(props: {
  icon: IconName;
  label: string;
  onClick: () => void;
  danger?: boolean;
  role?: "menuitem" | "menuitemcheckbox";
  checked?: boolean;
  children?: ReactNode;
}) {
  return (
    <button
      type="button"
      role={props.role ?? "menuitem"}
      aria-checked={props.checked}
      onClick={props.onClick}
      className={cx(
        "flex w-full items-center gap-2.5 rounded-[10px] border-0 bg-transparent px-3 py-2 text-left hover:bg-soft",
        props.danger && "text-err",
      )}
    >
      <Icon name={props.icon} />
      {props.label}
      {props.children}
    </button>
  );
}

type HeaderProps = {
  sessions: Session[];
  pickSession: (id: string) => void;
  title: string | null;
  terminalOpen: boolean;
  toggleTerminal: () => void;
  showTerminal: boolean;
};

export function Header({ sessions, pickSession, title, terminalOpen, toggleTerminal, showTerminal }: HeaderProps) {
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
    <header className="relative z-10 flex items-center gap-3 border-b border-line bg-surface px-4 py-3 md:px-6">
      <div className="md:hidden">
        <Logo size={30} />
      </div>
      <div className="relative min-w-0 max-w-[460px] flex-1">
        <label htmlFor="q" className="sr-only">
          Search all sessions
        </label>
        <span className="pointer-events-none absolute left-3 top-3 text-muted">
          <Icon name="search" size={16} />
        </span>
        <input
          id="q"
          type="search"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          placeholder="Search all sessions"
          className={cx(inputClass, "pl-9")}
        />
        {q && (
          <Card className="absolute inset-x-0 top-[calc(100%+6px)] flex flex-col gap-0.5 p-1.5 shadow-lg">
            {loading ? (
              <div className="px-2.5 py-2 text-muted">Searching…</div>
            ) : (
              <>
                {hits.map((h) => (
                  <button
                    key={`${h.session_id}-${h.message_id}`}
                    type="button"
                    onClick={() => {
                      pickSession(h.session_id);
                      setQuery("");
                    }}
                    className="block w-full rounded-lg border-0 bg-transparent px-2.5 py-2 text-left hover:bg-soft"
                  >
                    <div className="font-semibold">{sessions.find((s) => s.id === h.session_id)?.title ?? h.session_id}</div>
                    <div className="text-xs text-muted">{h.snippet}</div>
                  </button>
                ))}
                {hits.length === 0 && <div className="px-2.5 py-2 text-muted">{error || "No sessions match."}</div>}
              </>
            )}
          </Card>
        )}
      </div>
      {title && <h1 className="hidden text-base font-semibold md:block">{title}</h1>}
      {showTerminal && (
        <IconButton
          icon="terminal"
          label="Terminal"
          className={cx("ml-auto max-md:hidden", terminalOpen && "border-accent text-accent")}
          aria-pressed={terminalOpen}
          onClick={toggleTerminal}
        />
      )}
    </header>
  );
}

export function MobileNav({ page, setPage }: { page: Page; setPage: (p: Page) => void }) {
  return (
    <nav aria-label="Main" className="flex border-t border-line bg-surface pb-[env(safe-area-inset-bottom)] md:hidden">
      {mobileItems.map((n) => (
        <button
          key={n.page}
          type="button"
          aria-current={page === n.page}
          onClick={() => setPage(n.page)}
          className={cx(
            "flex min-h-14 flex-1 flex-col items-center justify-center gap-0.5 border-0 bg-transparent text-[11px]",
            page === n.page ? "font-bold text-accent" : "text-muted",
          )}
        >
          <Icon name={n.icon} size={22} />
          {n.label}
        </button>
      ))}
    </nav>
  );
}
