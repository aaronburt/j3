import { useCallback, useEffect, useState } from "react";
import {
  createSession,
  listCrons,
  listSessions,
  logout as apiLogout,
  me,
  type CronJSON,
  type Page,
  type Session,
  type SessionJSON,
} from "./api";
import { Brain } from "./Brain";
import { Chat } from "./Chat";
import { Crons } from "./Crons";
import { Login } from "./Login";
import { Network } from "./Network";
import { Settings, type Flavour } from "./Settings";
import { Header, MobileNav, Sidebar } from "./Shell";
import { relativeTime } from "./time";
import { Card, IconButton, Row } from "./ui";

const titles: Partial<Record<Page, string>> = {
  brain: "Brain",
  network: "Network and security",
  crons: "Scheduled jobs",
  settings: "Settings",
  sessions: "Sessions",
};

export type AppState = { sessions: Session[] };

function toSession(s: SessionJSON): Session {
  const when = relativeTime(s.updated_at) || "now";
  const meta = s.provider ? `${when} · ${s.provider}` : when;
  return { id: s.id, title: s.title, meta, snippet: "" };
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

export function App() {
  const theme = useTheme();
  const [authed, setAuthed] = useState<boolean | null>(null);
  const [state, setState] = useState<AppState>({ sessions: [] });
  const [crons, setCrons] = useState<CronJSON[]>([]);
  const [page, setPage] = useState<Page>("chat");
  const [sessionId, setSessionId] = useState("");
  const [terminal, setTerminal] = useState(false);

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
      setCrons([]);
      setSessionId("");
      setPage("chat");
    };
    window.addEventListener("jammy:unauthorized", onUnauthorized);
    return () => window.removeEventListener("jammy:unauthorized", onUnauthorized);
  }, []);

  useEffect(() => {
    if (!authed) return;
    let cancel = false;
    listSessions().then(
      (list) => {
        if (!cancel) setState({ sessions: list.map(toSession) });
      },
      () => {
        if (!cancel) setState({ sessions: [] });
      },
    );
    return () => {
      cancel = true;
    };
  }, [authed]);

  const refreshCrons = useCallback(() => {
    listCrons().then(setCrons, () => {});
  }, []);

  const refreshSessions = useCallback(() => {
    listSessions().then(
      (list) => setState({ sessions: list.map(toSession) }),
      () => {},
    );
  }, []);

  useEffect(() => {
    if (!authed) return;
    refreshCrons();
  }, [authed, refreshCrons]);

  useEffect(() => {
    if (!authed) return;
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    const ws = new WebSocket(`${proto}//${location.host}/ws`);
    ws.onmessage = (ev) => {
      if (typeof ev.data !== "string") return;
      try {
        const msg: unknown = JSON.parse(ev.data);
        if (typeof msg === "object" && msg !== null && "type" in msg && msg.type === "cron_completed") {
          refreshCrons();
          refreshSessions();
        }
      } catch {
      }
    };
    return () => ws.close();
  }, [authed, refreshCrons, refreshSessions]);

  if (authed === null) return <div className="p-6 text-muted">Loading…</div>;

  if (!authed) {
    return <Login onLogin={() => setAuthed(true)} />;
  }

  const pickSession = (id: string) => {
    setSessionId(id);
    setPage("chat");
  };

  const newChat = () => {
    void createSession().then(
      (created) => {
        setState((s) => ({ ...s, sessions: [toSession(created), ...s.sessions] }));
        pickSession(created.id);
      },
      () => {},
    );
  };

  const logout = () => {
    void apiLogout().catch(() => {});
    setAuthed(false);
    setState({ sessions: [] });
    setCrons([]);
    setSessionId("");
    setPage("chat");
  };

  const isChat = page === "chat";

  return (
    <div className="flex h-dvh bg-bg text-fg">
      <Sidebar
        page={page}
        setPage={setPage}
        sessions={state.sessions}
        sessionId={sessionId}
        pickSession={pickSession}
        newChat={newChat}
        user=""
        blocked={0}
        dark={theme.dark}
        toggleDark={theme.toggleDark}
        logout={logout}
      />
      <main className="flex min-w-0 flex-1 flex-col">
        <Header
          sessions={state.sessions}
          pickSession={pickSession}
          title={titles[page] ?? null}
          terminalOpen={terminal}
          toggleTerminal={() => setTerminal(!terminal)}
          showTerminal={isChat}
        />
        {isChat && (
          <Chat
            snap={{ chats: {}, model: "", context: 0, tokens: "", cost: "" }}
            sessionId={sessionId}
            setItems={() => {}}
            terminalOpen={terminal}
            closeTerminal={() => setTerminal(false)}
          />
        )}
        {page === "sessions" && (
          <div className="min-h-0 flex-1 overflow-auto p-4">
            <div className="mb-3">
              <IconButton icon="plus" label="New session" tone="primary" size={44} wide className="w-full" onClick={newChat} />
            </div>
            <Card>
              {state.sessions.map((s, i) => (
                <Row key={s.id} className={i === 0 ? "border-t-0" : undefined}>
                  <button type="button" onClick={() => pickSession(s.id)} className="min-w-0 flex-1 border-0 bg-transparent p-0 text-left">
                    <div className="truncate font-semibold">{s.title}</div>
                    <div className="text-xs text-muted">{s.meta}</div>
                  </button>
                </Row>
              ))}
            </Card>
          </div>
        )}
        {page === "brain" && <Brain snap={{ soul: "", memory: "", skills: [] }} />}
        {page === "network" && (
          <Network allow={[]} audit={[]} addDomain={() => {}} removeDomain={() => {}} />
        )}
        {page === "crons" && <Crons crons={crons} refresh={refreshCrons} onOpen={pickSession} />}
        {page === "settings" && (
          <Settings
            snap={{ providers: [], fallback: "", policies: {}, containers: [] }}
            setPolicy={() => {}}
            flavour={theme.flavour}
            setFlavour={theme.setFlavour}
            dark={theme.dark}
            toggleDark={theme.toggleDark}
            logout={logout}
          />
        )}
        <MobileNav page={page} setPage={setPage} />
      </main>
    </div>
  );
}
