import { useEffect, useState } from "react";
import { api, type ChatItem, type Page, type Policy, type Snapshot } from "./api";
import { Brain } from "./Brain";
import { Chat } from "./Chat";
import { Crons } from "./Crons";
import { Login } from "./Login";
import { Network } from "./Network";
import { Settings, type Flavour } from "./Settings";
import { Header, MobileNav, Sidebar } from "./Shell";
import { Card, IconButton, Row } from "./ui";

const titles: Partial<Record<Page, string>> = {
  brain: "Brain",
  network: "Network and security",
  crons: "Scheduled jobs",
  settings: "Settings",
  sessions: "Sessions",
};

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
  const [authed, setAuthed] = useState(() => sessionStorage.getItem("authed") === "1");
  const [snap, setSnap] = useState<Snapshot | null>(null);
  const [page, setPage] = useState<Page>("chat");
  const [sessionId, setSessionId] = useState("s1");
  const [terminal, setTerminal] = useState(false);

  useEffect(() => {
    if (authed) void api.load().then(setSnap);
  }, [authed]);

  if (!authed) {
    return (
      <Login
        onLogin={() => {
          sessionStorage.setItem("authed", "1");
          setAuthed(true);
        }}
      />
    );
  }

  if (!snap) return <div className="p-6 text-muted">Loading…</div>;

  const update = (fn: (s: Snapshot) => Snapshot) => setSnap((s) => (s ? fn(s) : s));

  const setItems = (id: string, fn: (items: ChatItem[]) => ChatItem[]) =>
    update((s) => ({ ...s, chats: { ...s.chats, [id]: fn(s.chats[id] ?? []) } }));

  const pickSession = (id: string) => {
    setSessionId(id);
    setPage("chat");
  };

  const newChat = () => {
    const id = `s${Date.now()}`;
    update((s) => ({
      ...s,
      sessions: [{ id, title: "New session", meta: "now", snippet: "" }, ...s.sessions],
      chats: { ...s.chats, [id]: [] },
    }));
    pickSession(id);
  };

  const addDomain = (domain: string) =>
    update((s) => ({
      ...s,
      allow: s.allow.some((a) => a.domain === domain) ? s.allow : [...s.allow, { domain, by: "you" }],
      audit: s.audit.map((e) => (e.domain === domain ? { ...e, ok: true } : e)),
    }));

  const removeDomain = (domain: string) => update((s) => ({ ...s, allow: s.allow.filter((a) => a.domain !== domain) }));

  const setEnabled = (id: string, enabled: boolean) =>
    update((s) => ({ ...s, crons: s.crons.map((c) => (c.id === id ? { ...c, enabled } : c)) }));

  const setPolicy = (tool: string, p: Policy) => update((s) => ({ ...s, policies: { ...s.policies, [tool]: p } }));

  const logout = () => {
    sessionStorage.removeItem("authed");
    setAuthed(false);
    setSnap(null);
    setPage("chat");
  };

  const blocked = snap.audit.filter((a) => !a.ok).length;
  const isChat = page === "chat";

  return (
    <div className="flex h-dvh bg-bg text-fg">
      <Sidebar
        page={page}
        setPage={setPage}
        sessions={snap.sessions}
        sessionId={sessionId}
        pickSession={pickSession}
        newChat={newChat}
        user={snap.user}
        blocked={blocked}
        dark={theme.dark}
        toggleDark={theme.toggleDark}
        logout={logout}
      />
      <main className="flex min-w-0 flex-1 flex-col">
        <Header
          sessions={snap.sessions}
          pickSession={pickSession}
          title={titles[page] ?? null}
          terminalOpen={terminal}
          toggleTerminal={() => setTerminal(!terminal)}
          showTerminal={isChat}
        />
        {isChat && (
          <Chat snap={snap} sessionId={sessionId} setItems={setItems} terminalOpen={terminal} closeTerminal={() => setTerminal(false)} />
        )}
        {page === "sessions" && (
          <div className="min-h-0 flex-1 overflow-auto p-4">
            <div className="mb-3">
              <IconButton icon="plus" label="New session" tone="primary" size={44} wide className="w-full" onClick={newChat} />
            </div>
            <Card>
              {snap.sessions.map((s, i) => (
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
        {page === "brain" && <Brain snap={snap} />}
        {page === "network" && <Network allow={snap.allow} audit={snap.audit} addDomain={addDomain} removeDomain={removeDomain} />}
        {page === "crons" && <Crons crons={snap.crons} setEnabled={setEnabled} />}
        {page === "settings" && (
          <Settings
            snap={snap}
            setPolicy={setPolicy}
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
