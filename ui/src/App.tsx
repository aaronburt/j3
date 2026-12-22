import { useCallback, useEffect, useRef, useState } from "react";
import { Activity } from "./Activity";
import {
  ApiError,
  createSession,
  deleteSession,
  listApps,
  listAudit,
  listApprovals,
  listCrons,
  listGoals,
  listMessages,
  listSessions,
  logout as apiLogout,
  logoutAll as apiLogoutAll,
  me,
  type AppJSON,
  type ApprovalJSON,
  type AuditEntry,
  type ChatItem,
  type CronJSON,
  type GoalJSON,
  type Page,
  type Session,
  type SessionJSON,
} from "./api";
import { Apps } from "./Apps";
import { Brain } from "./Brain";
import { Chat } from "./Chat";
import { CommandPalette } from "./CommandPalette";
import { Crons } from "./Crons";
import { reportTimeZone } from "./timeZone";
import { Goals } from "./Goals";
import { Login } from "./Login";
import { dropPendingApprovals } from "./messages";
import { Network, blockedCount } from "./Network";
import { Settings, type Flavour, type ToolVisibility } from "./Settings";
import { Dock, HistoryPanel, Topbar } from "./Shell";
import { relativeTime } from "./time";
import { cx } from "./ui";
import { Socket } from "./ws";

const titles: Partial<Record<Page, string>> = {
  apps: "Apps",
  brain: "Brain",
  network: "Network and security",
  goals: "Goals",
  crons: "Scheduled jobs",
  activity: "Activity",
  settings: "Settings",
  sessions: "Sessions",
};

type SessionRow = Session & { provider: string; model: string };

export type AppState = { sessions: SessionRow[] };

const noItems: ChatItem[] = [];

function dropPendingChats(all: Record<string, ChatItem[]>): Record<string, ChatItem[]> {
  let changed = false;
  const next: Record<string, ChatItem[]> = {};
  for (const [id, items] of Object.entries(all)) {
    const updated = dropPendingApprovals(items);
    if (updated !== items) changed = true;
    next[id] = updated;
  }
  return changed ? next : all;
}

function toSession(s: SessionJSON): SessionRow {
  const when = relativeTime(s.updated_at) || "now";
  const meta = s.provider ? `${when} · ${s.provider}` : when;
  return { id: s.id, title: s.title, meta, snippet: "", parentId: s.parent_id || undefined, provider: s.provider, model: s.model };
}

function sessionIdFromHash(): string {
  const hash = window.location.hash.replace(/^#/, "");
  if (!hash) return "";
  return new URLSearchParams(hash).get("id")?.trim() ?? "";
}

function sessionHash(id: string): string {
  return `#id=${encodeURIComponent(id)}`;
}

function useTheme() {
  const [dark, setDark] = useState(
    () => (localStorage.getItem("theme") ?? (matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light")) === "dark",
  );
  const [flavour, setFlavour] = useState<Flavour>(() => (localStorage.getItem("flavour") as Flavour | null) ?? "strawberry");

  useEffect(() => {
    document.documentElement.dataset.theme = dark ? "dark" : "light";
    localStorage.setItem("theme", dark ? "dark" : "light");
  }, [dark]);

  useEffect(() => {
    if (flavour === "strawberry") delete document.documentElement.dataset.flavour;
    else document.documentElement.dataset.flavour = flavour;
    localStorage.setItem("flavour", flavour);
  }, [flavour]);

  return { dark, toggleDark: () => setDark((d) => !d), flavour, setFlavour };
}

function useToolVisibility() {
  const [toolVisibility, setToolVisibility] = useState<ToolVisibility>(() => {
    const saved = localStorage.getItem("toolVisibility");
    return saved === "hidden" || saved === "always" ? saved : "auto";
  });

  useEffect(() => {
    localStorage.setItem("toolVisibility", toolVisibility);
  }, [toolVisibility]);

  return { toolVisibility, setToolVisibility };
}

export function App() {
  const theme = useTheme();
  const toolPrefs = useToolVisibility();
  const [authed, setAuthed] = useState<boolean | null>(null);
  const [state, setState] = useState<AppState>({ sessions: [] });
  const [audit, setAudit] = useState<AuditEntry[]>([]);
  const [crons, setCrons] = useState<CronJSON[]>([]);
  const [apps, setApps] = useState<AppJSON[]>([]);
  const [appId, setAppId] = useState("");
  // A "needs approval" notification links to #approvals, a sign-in alert to #devices.
  const [page, setPage] = useState<Page>(() =>
    window.location.hash === "#approvals" ? "crons" : window.location.hash === "#devices" ? "settings" : "chat",
  );
  const [approvals, setApprovals] = useState<ApprovalJSON[]>([]);
  const [goals, setGoals] = useState<GoalJSON[]>([]);
  const [sessionId, setSessionId] = useState("");
  const [historyOpen, setHistoryOpen] = useState(() => window.innerWidth > 760);
  const [terminal, setTerminal] = useState(false);
  const [chats, setChats] = useState<Record<string, ChatItem[]>>({});
  const [socket, setSocket] = useState<Socket | null>(null);
  const [actionError, setActionError] = useState("");
  const [connected, setConnected] = useState(false);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const freshChatBusy = useRef(false);

  const setChatItems = useCallback((id: string, fn: (items: ChatItem[]) => ChatItem[]) => {
    setChats((all) => ({ ...all, [id]: fn(all[id] ?? []) }));
  }, []);

  const refreshCrons = useCallback(() => {
    listCrons().then(setCrons, () => {});
  }, []);

  const refreshApps = useCallback(() => {
    listApps().then(setApps, () => {});
  }, []);

  const refreshApprovals = useCallback(() => {
    listApprovals().then(setApprovals, () => {});
  }, []);

  const refreshGoals = useCallback(() => {
    listGoals().then(setGoals, () => {});
  }, []);

  const refreshSessions = useCallback(() => {
    listSessions().then(
      (list) => setState({ sessions: list.map(toSession) }),
      () => {},
    );
  }, []);

  const refreshAudit = useCallback(() => {
    listAudit(100).then(setAudit, () => {});
  }, []);

  const sessionPatched = useCallback((updated: SessionJSON) => {
    setState((s) => ({ sessions: s.sessions.map((x) => (x.id === updated.id ? toSession(updated) : x)) }));
  }, []);

  useEffect(() => {
    let cancel = false;
    me().then(
      () => {
        if (!cancel) setAuthed(true);
      },
      () => {
        if (!cancel) setAuthed(false);
      },
    );
    return () => {
      cancel = true;
    };
  }, []);

  useEffect(() => {
    const onUnauthorized = () => {
      setAuthed(false);
      setState({ sessions: [] });
      setAudit([]);
      setCrons([]);
      setApps([]);
      setAppId("");
      setApprovals([]);
      setGoals([]);
      setSessionId("");
      setPage("chat");
      setChats({});
      setActionError("");
      setPaletteOpen(false);
    };
    window.addEventListener("jammy:unauthorized", onUnauthorized);
    return () => window.removeEventListener("jammy:unauthorized", onUnauthorized);
  }, []);

  useEffect(() => {
    if (!authed) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setPaletteOpen((v) => !v);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [authed]);

  useEffect(() => {
    if (!authed) return;
    let cancel = false;
    listSessions().then(
      (list) => {
        if (cancel) return;
        const sessions = list.map(toSession);
        setState({ sessions });
        const linked = sessionIdFromHash();
        setSessionId((current) => {
          if (current && sessions.some((s) => s.id === current)) return current;
          if (linked && sessions.some((s) => s.id === linked)) return linked;
          return sessions[0]?.id || "";
        });
      },
      () => {
        if (!cancel) setState({ sessions: [] });
      },
    );
    return () => {
      cancel = true;
    };
  }, [authed]);

  useEffect(() => {
    if (!authed) return;
    const sock = new Socket();
    setSocket(sock);
    return () => {
      sock.close();
      setSocket(null);
    };
  }, [authed]);

  useEffect(() => {
    if (!socket) {
      setConnected(false);
      return;
    }
    const apply = (open: boolean) => {
      setConnected(open);
      // Turns outlive the connection, so their approvals stay on screen while
      // offline and are replayed once the chat is watched again.
      if (open) setChats((all) => dropPendingChats(all));
    };
    apply(socket.status === "open");
    return socket.onStatus((status) => apply(status === "open"));
  }, [socket]);

  useEffect(() => {
    if (!socket) return;
    let cancel = false;
    const off = socket.onEvent((event) => {
      if (event.type === "session_updated" || event.type === "turn_done") {
        listSessions().then(
          (list) => {
            if (cancel) return;
            const rows = list.map(toSession);
            setState({ sessions: rows });
            // A session deleted on another device: fall back to a remaining one.
            setSessionId((cur) => (cur && !rows.some((r) => r.id === cur) ? (rows[0]?.id ?? "") : cur));
          },
          () => {},
        );
      } else if (event.type === "cron_completed") {
        refreshCrons();
        refreshSessions();
        refreshApps();
      } else if (event.type === "goal_checkin") {
        refreshGoals();
        refreshSessions();
      } else if (event.type === "approvals_changed") {
        refreshApprovals();
      } else if (event.type === "egress_blocked") {
        refreshAudit();
      }
      // Tools change apps and their refresh jobs; the server announces the rest.
      if (event.type === "apps_changed" || event.type === "turn_done" || (event.type === "tool_end" && /^(app|schedule)_/.test(event.name ?? ""))) {
        refreshApps();
      }
    });
    return () => {
      cancel = true;
      off();
    };
  }, [socket, refreshCrons, refreshSessions, refreshAudit, refreshApps, refreshApprovals, refreshGoals]);

  // Check-ins and chats both change goals, so reload on opening the page and
  // whenever a turn ends or a check-in starts.
  useEffect(() => {
    if (!socket) return;
    return socket.onEvent((event) => {
      if (event.type === "turn_done" || event.type === "turn_started") refreshGoals();
    });
  }, [socket, refreshGoals]);

  useEffect(() => {
    if (authed && connected) refreshGoals();
  }, [authed, connected, page, refreshGoals]);

  // Also covers requests made while this device was disconnected.
  useEffect(() => {
    if (authed && connected) refreshApprovals();
  }, [authed, connected, refreshApprovals]);

  useEffect(() => {
    if (!sessionId || sessionIdFromHash() === sessionId) return;
    window.history.replaceState(null, "", sessionHash(sessionId));
  }, [sessionId]);

  useEffect(() => {
    const onHashChange = () => {
      if (window.location.hash === "#approvals") {
        setPage("crons");
        return;
      }
      if (window.location.hash === "#devices") {
        setPage("settings");
        return;
      }
      const id = sessionIdFromHash();
      if (!id || !state.sessions.some((s) => s.id === id)) return;
      setActionError("");
      setSessionId(id);
      setPage("chat");
    };
    window.addEventListener("hashchange", onHashChange);
    return () => window.removeEventListener("hashchange", onHashChange);
  }, [state.sessions]);

  useEffect(() => {
    if (!authed) return;
    let cancel = false;
    listAudit(100).then(
      (rows) => {
        if (!cancel) setAudit(rows);
      },
      () => {},
    );
    return () => {
      cancel = true;
    };
  }, [authed]);

  useEffect(() => {
    if (!authed) return;
    reportTimeZone();
    // A phone can change zone while the app stays open in the background.
    const onVisible = () => {
      if (document.visibilityState === "visible") reportTimeZone();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => document.removeEventListener("visibilitychange", onVisible);
  }, [authed]);

  useEffect(() => {
    if (!authed) return;
    refreshCrons();
    refreshApps();
  }, [authed, refreshCrons, refreshApps]);
  if (authed === null) return <div className="p-6 text-muted">Loading…</div>;

  if (!authed) {
    return (
      <Login
        onLogin={() => {
          setActionError("");
          setAuthed(true);
        }}
      />
    );
  }

  const navigate = (next: Page) => {
    if (next === "apps") setAppId("");
    setPage(next);
    if (window.innerWidth <= 760) setHistoryOpen(false);
  };

  // Drops a blank "New session" the user clicked away from without sending a prompt.
  // The server-side message count is re-checked so a prompt sent from another device is never lost.
  const discardIfEmpty = async (id: string) => {
    const row = state.sessions.find((s) => s.id === id);
    if (!row || row.title !== "New session") return;
    if ((chats[id]?.length ?? 0) > 0) return;
    try {
      const rows = await listMessages(id);
      if (rows.length > 0) return;
      await deleteSession(id);
      setState((s) => ({ ...s, sessions: s.sessions.filter((x) => x.id !== id) }));
      setChats((c) => {
        if (!(id in c)) return c;
        const { [id]: _drop, ...rest } = c;
        return rest;
      });
    } catch {
      // Best effort: a leftover blank session is harmless and gets reused by New chat.
    }
  };

  const openApp = (id: string) => {
    setAppId(id);
    setPage("apps");
    if (window.innerWidth <= 760) setHistoryOpen(false);
  };

  const pickSession = (id: string) => {
    if (sessionId && sessionId !== id) void discardIfEmpty(sessionId);
    setActionError("");
    setSessionId(id);
    setPage("chat");
    const next = sessionHash(id);
    if (window.location.hash !== next) window.history.pushState(null, "", next);
    if (window.innerWidth <= 760) setHistoryOpen(false);
  };

  const removeSession = async (id: string) => {
    setActionError("");
    try {
      await deleteSession(id);
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 404)) {
        setActionError(err instanceof ApiError ? err.message : "Could not delete chat.");
        return;
      }
    }
    const rest = state.sessions.filter((x) => x.id !== id);
    setState({ sessions: rest });
    setChats((c) => {
      const { [id]: _drop, ...others } = c;
      return others;
    });
    if (id === sessionId) {
      const next = rest[0]?.id ?? "";
      setSessionId(next);
      window.history.replaceState(null, "", next ? sessionHash(next) : window.location.pathname + window.location.search);
    }
  };

  const newChat = async () => {
    if (freshChatBusy.current) return;
    freshChatBusy.current = true;
    setActionError("");
    try {
      const ordered = sessionId
        ? [...state.sessions].sort((a, b) => Number(b.id === sessionId) - Number(a.id === sessionId))
        : state.sessions;
      for (const s of ordered) {
        if (s.title !== "New session") continue;
        const rows = await listMessages(s.id).catch(() => null);
        if (rows && rows.length === 0) {
          pickSession(s.id);
          return;
        }
      }
      const created = await createSession();
      setState((s) => ({ ...s, sessions: [toSession(created), ...s.sessions] }));
      pickSession(created.id);
    } catch (err) {
      setActionError(err instanceof ApiError ? err.message : "Could not create session.");
    } finally {
      freshChatBusy.current = false;
    }
  };

  const logout = async (everywhere = false) => {
    setActionError("");
    try {
      await (everywhere ? apiLogoutAll() : apiLogout());
    } catch (err) {
      if (!(err instanceof ApiError && err.status === 401)) {
        setActionError(err instanceof ApiError ? err.message : "Log out failed.");
        return;
      }
    }
    setAuthed(false);
    setState({ sessions: [] });
    setAudit([]);
    setCrons([]);
    setApps([]);
    setAppId("");
    setSessionId("");
    setPage("chat");
    setChats({});
    setPaletteOpen(false);
    window.history.replaceState(null, "", window.location.pathname + window.location.search);
  };

  const isChat = page === "chat";
  const session = state.sessions.find((s) => s.id === sessionId);
  const items = sessionId ? (chats[sessionId] ?? noItems) : noItems;
  const hasMessages = sessionId ? (chats[sessionId]?.length ?? 0) > 0 : false;
  const topTitle = isChat ? (session && hasMessages ? session.title : "New chat") : (titles[page] ?? "");
  const recentSessions = state.sessions.filter((s) => s.id !== sessionId && s.title !== "New session").slice(0, 2);

  return (
    <>
      <div className="aura" aria-hidden="true">
        <i />
        <i />
      </div>
      <div className={cx("app", historyOpen && "hist-open", historyOpen && "nav-open")}>
        <Dock
          page={page}
          setPage={navigate}
          historyOpen={historyOpen}
          toggleHistory={() => setHistoryOpen((v) => !v)}
          newChat={() => void newChat()}
          blocked={blockedCount(audit)}
          approvals={approvals.length}
          questions={goals.filter((g) => g.question).length}
          dark={theme.dark}
          toggleDark={theme.toggleDark}
        />
        <HistoryPanel
          sessions={state.sessions}
          sessionId={sessionId}
          pickSession={pickSession}
          deleteSession={(id) => void removeSession(id)}
          apps={apps}
          appId={page === "apps" ? appId : ""}
          openApp={openApp}
        />
        <div className="stage">
          <Topbar title={topTitle} chat={isChat} onNavigate={navigate} onLogout={() => void logout()} onPalette={() => setPaletteOpen(true)} />
          {actionError && (
            <div role="alert" className="err-card mx-5 mb-2">
              {actionError}
            </div>
          )}
          {isChat && (
            <Chat
              sessionId={sessionId}
              session={session}
              items={items}
              setItems={setChatItems}
              onSessionPatched={sessionPatched}
              socket={socket}
              connected={connected}
              terminalOpen={terminal}
              toggleTerminal={() => setTerminal(!terminal)}
              closeTerminal={() => setTerminal(false)}
              recentSessions={recentSessions}
              onPickSession={pickSession}
              toolVisibility={toolPrefs.toolVisibility}
            />
          )}
          {page === "apps" && <Apps apps={apps} activeId={appId} onOpen={setAppId} refresh={refreshApps} />}
          {page === "brain" && <Brain />}
          {page === "network" && <Network audit={audit} setAudit={setAudit} />}
          {page === "goals" && <Goals goals={goals} refresh={refreshGoals} onOpen={pickSession} />}
          {page === "crons" && <Crons crons={crons} refresh={refreshCrons} onOpen={pickSession} approvals={approvals} refreshApprovals={refreshApprovals} />}
          {page === "activity" && <Activity socket={socket} sessions={state.sessions} onOpen={pickSession} />}
          {page === "settings" && (
            <Settings
              flavour={theme.flavour}
              setFlavour={theme.setFlavour}
              dark={theme.dark}
              toggleDark={theme.toggleDark}
              toolVisibility={toolPrefs.toolVisibility}
              setToolVisibility={toolPrefs.setToolVisibility}
              logout={() => void logout()}
              logoutEverywhere={() => void logout(true)}
            />
          )}
        </div>
        {historyOpen && <button type="button" className="history-scrim" aria-label="Close history" onClick={() => setHistoryOpen(false)} />}
      </div>
      {paletteOpen && (
        <CommandPalette
          sessions={state.sessions}
          onClose={() => setPaletteOpen(false)}
          onPickSession={pickSession}
          onNewChat={() => void newChat()}
          onNavigate={navigate}
          onToggleHistory={() => setHistoryOpen((v) => !v)}
          onToggleTheme={theme.toggleDark}
          onLogout={() => void logout()}
        />
      )}
    </>
  );
}
