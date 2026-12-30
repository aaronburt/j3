import { useCallback, useEffect, useMemo, useRef, useState, type ReactElement } from "react";
import { Activity } from "./Activity";
import {
  ApiError,
  createSession,
  deleteSession,
  listApps,
  listAudit,
  listApprovals,
  replyApproval,
  listCrons,
  listGoals,
  listMessages,
  listNotices,
  listSessions,
  logout as apiLogout,
  logoutAll as apiLogoutAll,
  me,
  updateSession,
  type AppJSON,
  type ApprovalJSON,
  type AuditEntry,
  type ChatItem,
  type CronJSON,
  type GoalJSON,
  type NoticeJSON,
  type Page,
  type Session,
  type SessionJSON,
} from "./api";
import { Apps } from "./Apps";
import { Brain } from "./Brain";
import { Chat, type FirstMessage } from "./Chat";
import { CommandPalette } from "./CommandPalette";
import { reportTimeZone } from "./timeZone";
import { answerCard } from "./cards";
import { GoalForm, GoalView } from "./Goals";
import { GoalsSide, type GoalPick } from "./GoalsSide";
import { Approvals, Home, PinnedApps } from "./Home";
import { JobForm, JobView } from "./Jobs";
import { Icon } from "./icons";
import { Login } from "./Login";
import { dropPendingApprovals } from "./messages";
import { Network } from "./Network";
import { Notifications } from "./Notifications";
import { Settings, type Flavour, type ToolVisibility } from "./Settings";
import { SettingsFrame, settingsPages } from "./SettingsFrame";
import { Dock, HistoryPanel, Topbar } from "./Shell";
import { noticeCards } from "./notices";
import { relativeTime } from "./time";
import { useWide } from "./wide";
import { cx } from "./ui";
import { Socket } from "./ws";

// The column beside the sidebar stays put across these. Only what it lists changes.
const listed: Page[] = ["home", "chat", "apps", "goals"];

const titles: Partial<Record<Page, string>> = {
  home: "Home",
  apps: "Apps",
  brain: "Settings",
  network: "Settings",
  goals: "Goals",
  activity: "Settings",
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
  return { id: s.id, title: s.title, meta, snippet: "", parentId: s.parent_id || undefined, provider: s.provider, model: s.model, goal: s.goal };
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
  const wide = useWide();
  const toolPrefs = useToolVisibility();
  const [authed, setAuthed] = useState<boolean | null>(null);
  const [state, setState] = useState<AppState>({ sessions: [] });
  const [audit, setAudit] = useState<AuditEntry[]>([]);
  const [crons, setCrons] = useState<CronJSON[]>([]);
  const [apps, setApps] = useState<AppJSON[]>([]);
  const [appId, setAppId] = useState("");
  // A "needs approval" notification links to #approvals, a sign-in alert to
  // #devices and a chat to #id=. Anything else starts on Home.
  const [page, setPage] = useState<Page>(() =>
    window.location.hash === "#devices" ? "settings" : sessionIdFromHash() ? "chat" : "home",
  );
  // A prompt typed on Home, waiting for its new chat to be ready.
  const [queued, setQueued] = useState<({ sessionId: string } & FirstMessage) | null>(null);
  const [starting, setStarting] = useState(false);
  const [approvals, setApprovals] = useState<ApprovalJSON[]>([]);
  const [ownApprovals, setOwnApprovals] = useState<ApprovalJSON[]>([]);
  const [notices, setNotices] = useState<NoticeJSON[]>([]);
  const [bellOpen, setBellOpen] = useState(false);
  const [goals, setGoals] = useState<GoalJSON[]>([]);
  const [pick, setPick] = useState<GoalPick | null>(null);
  const [goalsTab, setGoalsTab] = useState<"goals" | "jobs">("goals");
  const [sessionId, setSessionId] = useState("");
  // The chat list is beside every chat on a wide screen; this opens it on a narrow one.
  const [historyOpen, setHistoryOpen] = useState(false);
  const [terminal, setTerminal] = useState(false);
  const [chats, setChats] = useState<Record<string, ChatItem[]>>({});
  // Chats that are listed with the goals, including those of goals since deleted.
  const goalSessions = useMemo(
    () => new Set([...goals.map((g) => g.session_id), ...state.sessions.filter((s) => s.goal).map((s) => s.id)]),
    [goals, state.sessions],
  );
  // A goal's own chat opens beside the goals, wherever it was asked for.
  const goalChat = page === "chat" ? goals.find((g) => g.session_id === sessionId) : undefined;
  if (goalChat) {
    setPage("goals");
    setGoalsTab("goals");
    setPick({ kind: "goal", id: goalChat.id, tab: "chat" });
    setSessionId(state.sessions.find((s) => !goalSessions.has(s.id))?.id ?? "");
  }
  // Built while rendering, connected by the effect below.
  const socket = useMemo(() => (authed ? new Socket() : null), [authed]);
  const [openSocket, setOpenSocket] = useState<Socket | null>(null);
  const connected = socket !== null && openSocket === socket;
  const [actionError, setActionError] = useState("");
  const [paletteOpen, setPaletteOpen] = useState(false);
  const freshChatBusy = useRef(false);

  const setChatItems = useCallback((id: string, fn: (items: ChatItem[]) => ChatItem[]) => {
    setChats((all) => ({ ...all, [id]: fn(all[id] ?? []) }));
  }, []);

  // An approval leaves the chat's card too, whether or not that chat is open.
  const resolveInChats = useCallback((sessionId: string, toolCallId: string, state: "approved" | "denied") => {
    setChats((all) => {
      const items = all[sessionId];
      if (!items) return all;
      return { ...all, [sessionId]: items.map((x) => (x.type === "approval" && x.toolCallId === toolCallId && x.state === "pending" ? { ...x, state } : x)) };
    });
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

  const refreshNotices = useCallback(() => {
    listNotices().then(setNotices, () => {});
  }, []);

  const refreshGoals = useCallback(() => {
    return listGoals().then(setGoals, () => {});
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
      setOwnApprovals([]);
      setNotices([]);
      setBellOpen(false);
      setGoals([]);
      setPick(null);
      setSessionId("");
      setPage("home");
      setQueued(null);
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
          return sessions.find((s) => !s.goal)?.id || "";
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
    if (!socket) return;
    socket.open();
    return () => socket.close();
  }, [socket]);

  useEffect(() => {
    if (!socket) return;
    return socket.onStatus((status) => {
      setOpenSocket(status === "open" ? socket : null);
      // Turns outlive the connection, so their approvals stay on screen while
      // offline and are replayed once the chat is watched again.
      if (status === "open") setChats((all) => dropPendingChats(all));
      // A turn that loses its connection moves its requests to the inbox.
      else setOwnApprovals([]);
    });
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
      } else if (event.type === "notices_changed") {
        refreshNotices();
      } else if (event.type === "egress_blocked") {
        refreshAudit();
      }
      // Tools change apps and their refresh jobs; the server announces the rest.
      if (event.type === "apps_changed" || event.type === "turn_done" || (event.type === "tool_end" && /^(app|schedule)_/.test(event.name ?? ""))) {
        refreshApps();
        refreshCrons();
      }
    });
    return () => {
      cancel = true;
      off();
    };
  }, [socket, refreshCrons, refreshSessions, refreshAudit, refreshApps, refreshApprovals, refreshNotices, refreshGoals]);

  // Requests from turns this tab started are not in the server's inbox while the
  // tab is connected, so Home and the sidebar collect them here.
  useEffect(() => {
    if (!socket) return;
    return socket.onEvent((event) => {
      const sessionId = event.session_id ?? "";
      const id = event.tool_call_id ?? "";
      if (event.type === "approval_required" && socket.owns(sessionId)) {
        const request = { id, session_id: sessionId, title: "", tool: event.name ?? "", preview: event.text ?? "", reason: event.reason, can_always: event.can_always, created_at: new Date().toISOString() };
        setOwnApprovals((all) => [...all.filter((a) => a.id !== id), request]);
      } else if (event.type === "approval_resolved") {
        setOwnApprovals((all) => all.filter((a) => a.id !== id));
        resolveInChats(sessionId, id, event.text === "approved" ? "approved" : "denied");
      } else if (event.type === "turn_done") {
        setOwnApprovals((all) => all.filter((a) => a.session_id !== sessionId));
      }
    });
  }, [socket, resolveInChats]);

  // Check-ins and chats both change goals, so reload on opening the page and
  // whenever a turn ends or a check-in starts.
  useEffect(() => {
    if (!socket) return;
    return socket.onEvent((event) => {
      if (event.type === "turn_done" || event.type === "turn_started" || event.card_answer) refreshGoals();
    });
  }, [socket, refreshGoals]);

  useEffect(() => {
    if (authed && connected) refreshGoals();
  }, [authed, connected, page, refreshGoals]);

  useEffect(() => {
    if (authed && page === "goals") refreshCrons();
  }, [authed, page, refreshCrons]);

  // Also covers requests made while this device was disconnected.
  useEffect(() => {
    if (!authed || !connected) return;
    refreshApprovals();
    refreshNotices();
  }, [authed, connected, refreshApprovals, refreshNotices]);

  // An answered question leaves the bell with the goal's own copy of it.
  const questions = goals.filter((g) => g.question).length;
  useEffect(() => {
    if (authed) refreshNotices();
  }, [authed, questions, refreshNotices]);

  const goal = page === "goals" && pick?.kind === "goal" ? goals.find((g) => g.id === pick.id) : undefined;
  const goalTab = pick?.kind === "goal" ? pick.tab : "goal";
  // The address names the chat only while one is on screen, so a reload comes back to the same place.
  const chatOnScreen = page === "chat" ? sessionId : goal && goalTab === "chat" ? goal.session_id : "";
  useEffect(() => {
    if (!chatOnScreen) {
      if (page !== "chat" && window.location.hash) window.history.replaceState(null, "", window.location.pathname + window.location.search);
      return;
    }
    if (sessionIdFromHash() === chatOnScreen) return;
    window.history.replaceState(null, "", sessionHash(chatOnScreen));
  }, [chatOnScreen, page]);

  useEffect(() => {
    const onHashChange = () => {
      if (window.location.hash === "#approvals") {
        setPage("home");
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
    // Home and Goals always open on the greeting.
    setPick(null);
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
      if (wide) {
        setPage("home");
        return;
      }
      window.history.replaceState(null, "", next ? sessionHash(next) : window.location.pathname + window.location.search);
    }
  };

  /** Opens an empty chat, reusing a blank one, and returns its id. */
  const openEmptyChat = async (model = ""): Promise<string> => {
    if (freshChatBusy.current) return "";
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
          if (model && model !== s.model) sessionPatched(await updateSession(s.id, { model }));
          pickSession(s.id);
          return s.id;
        }
      }
      const created = await createSession(model);
      setState((s) => ({ ...s, sessions: [toSession(created), ...s.sessions] }));
      pickSession(created.id);
      return created.id;
    } catch (err) {
      setActionError(err instanceof ApiError ? err.message : "Could not create session.");
    } finally {
      freshChatBusy.current = false;
    }
    return "";
  };

  // A wide screen starts from the greeting, and the chat is made with its first message.
  const newChat = () => {
    if (wide) navigate("home");
    else void openEmptyChat();
  };

  const startChat = async (first: FirstMessage, model = ""): Promise<boolean> => {
    setStarting(true);
    const id = await openEmptyChat(model);
    if (id) setQueued({ sessionId: id, ...first });
    setStarting(false);
    return id !== "";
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
    setApprovals([]);
    setOwnApprovals([]);
    setNotices([]);
    setBellOpen(false);
    setGoals([]);
    setPick(null);
    setSessionId("");
    setPage("home");
    setQueued(null);
    setChats({});
    setPaletteOpen(false);
    window.history.replaceState(null, "", window.location.pathname + window.location.search);
  };

  const waiting = [
    ...approvals,
    ...ownApprovals
      .filter((o) => !approvals.some((a) => a.id === o.id))
      .map((o) => ({ ...o, title: state.sessions.find((s) => s.id === o.session_id)?.title ?? "" })),
  ];

  // This tab's own requests are answered over its connection, the rest through the inbox.
  const decideApproval = async (approval: ApprovalJSON, approve: boolean, always?: boolean) => {
    if (!socket || !ownApprovals.some((a) => a.id === approval.id)) return replyApproval(approval.id, approve, always);
    if (socket.status !== "open") throw new ApiError(0, "Not connected. Try again in a moment.");
    socket.send({ type: "approval_reply", tool_call_id: approval.id, approve, always });
    setOwnApprovals((all) => all.filter((a) => a.id !== approval.id));
    resolveInChats(approval.session_id, approval.id, approve ? "approved" : "denied");
  };

  const isChat = page === "chat";
  const session = state.sessions.find((s) => s.id === sessionId);
  const hasMessages = sessionId ? (chats[sessionId]?.length ?? 0) > 0 : false;
  const topTitle = isChat ? (session && hasMessages ? session.title : "New chat") : (titles[page] ?? "");
  const job = page === "goals" && pick?.kind === "job" ? crons.find((j) => j.id === pick.id) : undefined;
  const form = page === "goals" && (pick?.kind === "goal-form" || pick?.kind === "job-form") ? pick : undefined;
  const opened = Boolean(goal || job || form);
  // Everything but Apps and Settings shares one message box, so it holds still between them.
  const showsChat = isChat || (wide && page === "home") || (page === "goals" && (wide || opened));
  const goalSession = goal && state.sessions.find((s) => s.id === goal.session_id);
  const mainId = isChat ? sessionId : (goalSession?.id ?? "");
  const mainItems = mainId ? (chats[mainId] ?? noItems) : noItems;
  const formGoal = form?.kind === "goal-form" ? goals.find((g) => g.id === form.id) : undefined;
  const formJob = form?.kind === "job-form" ? crons.find((j) => j.id === form.id) : undefined;
  const showGoal = (id: string, tab: "goal" | "chat" = "goal") => setPick({ kind: "goal", id, tab });
  const goalsSide = <GoalsSide goals={goals} crons={crons} tab={goalsTab} setTab={setGoalsTab} pick={pick} setPick={setPick} />;

  let panel: ReactElement | undefined;
  if (goal && goalTab === "goal") {
    panel = (
      <GoalView
        key={goal.id}
        goal={goal}
        onAnswer={(answer, change) => {
          if (!socket || !connected) return false;
          socket.send({ type: "card_answer", session_id: goal.session_id, answer, change });
          setGoals((all) => all.map((g) => (g.id === goal.id && g.card ? { ...g, question: "", card: answerCard(g.card, answer) } : g)));
          return true;
        }}
        refresh={() => void refreshGoals()}
        onEdit={() => setPick({ kind: "goal-form", id: goal.id })}
        onDeleted={() => {
          setPick(null);
          void refreshGoals();
        }}
      />
    );
  } else if (job) {
    panel = (
      <JobView
        key={job.id}
        job={job}
        refresh={refreshCrons}
        onOpen={pickSession}
        onEdit={() => setPick({ kind: "job-form", id: job.id })}
        onDeleted={() => {
          setPick(null);
          refreshCrons();
        }}
      />
    );
  } else if (form?.kind === "goal-form") {
    panel = (
      <GoalForm
        key={`goal-form-${form.id ?? "new"}`}
        goal={formGoal}
        onCancel={() => (form.id ? showGoal(form.id) : setPick(null))}
        onSaved={(id) => void refreshGoals().then(() => showGoal(id))}
      />
    );
  } else if (form) {
    panel = (
      <JobForm
        key={`job-form-${form.id ?? "new"}`}
        job={formJob}
        onCancel={() => setPick(form.id ? { kind: "job", id: form.id } : null)}
        onSaved={(id) => {
          refreshCrons();
          setPick({ kind: "job", id });
        }}
      />
    );
  }

  const goalBar = opened && (
    <span className="goal-bar">
      {!wide && (
        <button type="button" className="round-btn" aria-label="Back to goals" onClick={() => setPick(null)}>
          <Icon name="chevronRight" className="rotate-180" />
        </button>
      )}
      {goal && (
        <span className="goal-switch" role="group" aria-label="Show">
          <button type="button" aria-pressed={goalTab === "goal"} onClick={() => showGoal(goal.id)}>
            Goal
          </button>
          <button type="button" aria-pressed={goalTab === "chat"} onClick={() => showGoal(goal.id, "chat")}>
            Chat
          </button>
        </span>
      )}
    </span>
  );
  const recentSessions = state.sessions.filter((s) => s.id !== sessionId && s.title !== "New session" && !goalSessions.has(s.id)).slice(0, 2);

  return (
    <>
      <div className={cx(
          "app",
          showsChat ? "on-chat" : `on-${page}`,
          (wide ? listed.includes(page) : isChat) && "hist-open",
          page === "goals" && "goals-listed",
          historyOpen && "nav-open",
          // These draw their own heading, so the bar above them holds only the menu.
          (settingsPages.includes(page) || (!showsChat && page !== "apps")) && "headed",
          showsChat && !isChat && !goal && "untitled",
        )}>
        <Dock
          page={page}
          setPage={navigate}
          historyOpen={historyOpen}
          toggleHistory={() => setHistoryOpen((v) => !v)}
          newChat={newChat}
          approvals={waiting.length}
          questions={questions}
          news={waiting.length + noticeCards(notices).length}
          bellOpen={bellOpen}
          toggleBell={() => setBellOpen((v) => !v)}
        />
        {bellOpen && (
          <Notifications
            approvals={waiting}
            onDecide={decideApproval}
            refreshApprovals={refreshApprovals}
            notices={notices}
            refreshNotices={refreshNotices}
            sessions={state.sessions}
            onOpenChat={pickSession}
            onNavigate={navigate}
            onClose={() => setBellOpen(false)}
          />
        )}
        <HistoryPanel
          sessions={state.sessions}
          sessionId={isChat ? sessionId : ""}
          pickSession={pickSession}
          deleteSession={(id) => void removeSession(id)}
          newChat={newChat}
          hidden={goalSessions}
          footer={wide && <PinnedApps apps={apps} onOpenApp={openApp} onOpenApps={() => navigate("apps")} />}
          goals={wide && goalsSide}
          onGoals={page === "goals"}
        />
        <div className="stage">
          <Topbar title={goalBar || topTitle} chat={isChat} onNavigate={navigate} onLogout={() => void logout()} onPalette={() => setPaletteOpen(true)} />
          {actionError && (
            <div role="alert" className="err-card mx-5 mb-2">
              {actionError}
            </div>
          )}
          {showsChat && (
            <Chat
              sessionId={mainId}
              session={isChat ? session : goalSession}
              items={mainItems}
              setItems={setChatItems}
              onSessionPatched={sessionPatched}
              socket={socket}
              connected={connected}
              terminalOpen={terminal}
              toggleTerminal={() => setTerminal(!terminal)}
              closeTerminal={() => setTerminal(false)}
              recentSessions={wide ? [] : recentSessions}
              apps={apps}
              onOpenApp={openApp}
              onPickSession={pickSession}
              toolVisibility={toolPrefs.toolVisibility}
              queued={queued}
              onQueuedSent={() => setQueued(null)}
              onStart={startChat}
              panel={panel}
              onSent={() => goal && showGoal(goal.id, "chat")}
              placeholder={goalSession && (goal?.question ? "Answer Jammy" : "Message Jammy about this goal")}
              below={wide && !isChat && <Approvals approvals={waiting} onDecide={decideApproval} onOpenChat={pickSession} refresh={refreshApprovals} />}
              emptyNote={goal && (goalSession ? "Nothing here yet. Jammy works on this goal in this chat, and you can talk to it here." : "This goal's chat was deleted. Its next check-in starts a new one.")}
            />
          )}
          {page === "home" && !wide && (
            <Home
              approvals={waiting}
              onDecide={decideApproval}
              refreshApprovals={refreshApprovals}
              goals={goals}
              apps={apps}
              starting={starting}
              onAsk={(text) => void startChat({ text, files: [] })}
              onOpenChat={pickSession}
              onOpenGoals={() => navigate("goals")}
              onOpenApp={openApp}
              onOpenApps={() => navigate("apps")}
            />
          )}
          {page === "apps" && <Apps apps={apps} activeId={appId} onOpen={setAppId} refresh={refreshApps} />}
          {page === "goals" && !showsChat && <div className="screen screen-goals">{goalsSide}</div>}
          {settingsPages.includes(page) && (
            <SettingsFrame page={page} onNavigate={navigate}>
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
              {page === "brain" && <Brain />}
              {(page === "activity" || page === "network") && (
                <Activity
                  network={page === "network" ? <Network audit={audit} setAudit={setAudit} /> : null}
                  onNetwork={(show) => navigate(show ? "network" : "activity")}
                  socket={socket}
                  sessions={state.sessions}
                  onOpen={pickSession}
                />
              )}
            </SettingsFrame>
          )}
        </div>
        {historyOpen && <button type="button" className="history-scrim" aria-label="Close history" onClick={() => setHistoryOpen(false)} />}
      </div>
      {paletteOpen && (
        <CommandPalette
          sessions={state.sessions}
          onClose={() => setPaletteOpen(false)}
          onPickSession={pickSession}
          onNewChat={newChat}
          onNavigate={navigate}
          onToggleTheme={theme.toggleDark}
          onLogout={() => void logout()}
        />
      )}
    </>
  );
}
