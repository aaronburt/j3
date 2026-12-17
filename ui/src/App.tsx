import { useCallback, useEffect, useState } from "react";
import {
  createSession,
  listSessions,
  logout as apiLogout,
  me,
  type ChatItem,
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
import { Socket } from "./ws";

const titles: Partial<Record<Page, string>> = {
  brain: "Brain",
  network: "Network and security",
  crons: "Scheduled jobs",
  settings: "Settings",
  sessions: "Sessions",
};

type SessionRow = Session & { provider: string; model: string };

export type AppState = { sessions: SessionRow[] };

const noItems: ChatItem[] = [];

function cancelPending(items: ChatItem[]): ChatItem[] {
  let changed = false;
  const next = items.map((item) => {
    if (item.type === "approval" && item.state === "pending") {
      changed = true;
      return { ...item, state: "cancelled" as const };
    }
    return item;
  });
  return changed ? next : items;
}

function cancelPendingChats(all: Record<string, ChatItem[]>): Record<string, ChatItem[]> {
  let changed = false;
  const next: Record<string, ChatItem[]> = {};
  for (const [id, items] of Object.entries(all)) {
    const updated = cancelPending(items);
    if (updated !== items) changed = true;
    next[id] = updated;
  }
  return changed ? next : all;
}

function toSession(s: SessionJSON): SessionRow {
  const when = relativeTime(s.updated_at) || "now";
  const meta = s.provider ? `${when} · ${s.provider}` : when;
  return { id: s.id, title: s.title, meta, snippet: "", provider: s.provider, model: s.model };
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
  const [page, setPage] = useState<Page>("chat");
  const [sessionId, setSessionId] = useState("");
  const [terminal, setTerminal] = useState(false);
  const [chats, setChats] = useState<Record<string, ChatItem[]>>({});
  const [socket, setSocket] = useState<Socket | null>(null);
  const [connected, setConnected] = useState(false);

  const setChatItems = useCallback((id: string, fn: (items: ChatItem[]) => ChatItem[]) => {
    setChats((all) => ({ ...all, [id]: fn(all[id] ?? []) }));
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
      setSessionId("");
      setPage("chat");
      setChats({});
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
      setChats((all) => cancelPendingChats(all));
    };
    apply(socket.status === "open");
    return socket.onStatus((status) => apply(status === "open"));
  }, [socket]);

  useEffect(() => {
    if (!socket) return;
    let cancel = false;
    const off = socket.onEvent((event) => {
      if (event.type !== "session_updated" && event.type !== "turn_done") return;
      listSessions().then(
        (list) => {
          if (!cancel) setState({ sessions: list.map(toSession) });
        },
        () => {},
      );
    });
    return () => {
      cancel = true;
      off();
    };
  }, [socket]);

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
    setSessionId("");
    setPage("chat");
    setChats({});
  };

  const isChat = page === "chat";
  const session = state.sessions.find((s) => s.id === sessionId);
  const items = sessionId ? (chats[sessionId] ?? noItems) : noItems;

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
            sessionId={sessionId}
            session={session}
            items={items}
            setItems={setChatItems}
            socket={socket}
            connected={connected}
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
        {page === "crons" && <Crons crons={[]} setEnabled={() => {}} />}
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
