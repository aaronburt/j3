import { useEffect, useRef, useState } from "react";
import { api, type ChatItem, type Snapshot } from "./api";
import { Icon } from "./icons";
import { Card, IconButton, Pill, cx, inputClass } from "./ui";

type Props = {
  snap: Snapshot;
  sessionId: string;
  setItems: (id: string, fn: (items: ChatItem[]) => ChatItem[]) => void;
  terminalOpen: boolean;
  closeTerminal: () => void;
};

export function Chat({ snap, sessionId, setItems, terminalOpen, closeTerminal }: Props) {
  const items = snap.chats[sessionId] ?? [];
  const [draft, setDraft] = useState("");
  const [running, setRunning] = useState(false);
  const abort = useRef<AbortController | null>(null);
  const end = useRef<HTMLDivElement>(null);

  useEffect(() => {
    end.current?.scrollIntoView({ block: "end" });
  }, [items, sessionId]);

  useEffect(() => () => abort.current?.abort(), [sessionId]);

  const send = async () => {
    const text = draft.trim();
    if (!text) return;
    setDraft("");
    setRunning(true);
    const ctl = new AbortController();
    abort.current = ctl;
    setItems(sessionId, (xs) => [...xs, { type: "user", text }, { type: "assistant", text: "" }]);
    await api.streamReply(
      text,
      (t) =>
        setItems(sessionId, (xs) => {
          const last = xs[xs.length - 1];
          return last?.type === "assistant" ? [...xs.slice(0, -1), { ...last, text: last.text + t }] : xs;
        }),
      ctl.signal,
    );
    setRunning(false);
  };

  const toggle = () => {
    if (running) {
      abort.current?.abort();
      setRunning(false);
    } else {
      void send();
    }
  };

  const decide = (index: number, state: "approved" | "denied") =>
    setItems(sessionId, (xs) => xs.map((x, i) => (i === index && x.type === "approval" ? { ...x, state } : x)));

  return (
    <>
      <div className="min-h-0 flex-1 overflow-auto p-4 md:p-6">
        <div className="mx-auto flex w-full max-w-[820px] flex-col gap-4">
          {items.map((item, i) => (
            <Item key={i} item={item} onDecide={(s) => decide(i, s)} />
          ))}
          <div ref={end} />
        </div>
      </div>

      {terminalOpen && <Terminal onClose={closeTerminal} />}

      <div className="border-t border-line bg-surface px-4 pb-4 pt-3 md:px-6">
        <div className="mx-auto flex max-w-[820px] flex-col gap-2">
          <div className="flex flex-wrap items-center gap-3">
            <button
              type="button"
              aria-haspopup="listbox"
              className="inline-flex items-center gap-1.5 rounded-[10px] border border-line bg-surface px-3 py-1 font-mono text-xs font-semibold"
            >
              {snap.model}
              <Icon name="chevron" size={12} />
            </button>
            <div className="ml-auto flex items-center gap-2.5 text-xs text-muted">
              <div role="img" aria-label={`Context ${snap.context} percent used`} className="h-1.5 w-24 overflow-hidden rounded-full bg-line">
                <div className="h-full bg-accent" style={{ width: `${snap.context}%` }} />
              </div>
              <span>
                {snap.tokens} · {snap.cost}
              </span>
            </div>
          </div>
          <div className="flex items-center gap-2.5">
            <label htmlFor="msg" className="sr-only">
              Message Jammy
            </label>
            <textarea
              id="msg"
              rows={1}
              value={draft}
              onChange={(e) => setDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !e.shiftKey && !running) {
                  e.preventDefault();
                  void send();
                }
              }}
              placeholder="Message Jammy"
              className={cx(inputClass, "h-11 min-h-11 flex-1 resize-none")}
            />
            <IconButton
              icon={running ? "stop" : "send"}
              label={running ? "Stop" : "Send"}
              tone={running ? "danger" : "primary"}
              size={44}
              onClick={toggle}
            />
          </div>
        </div>
      </div>
    </>
  );
}

function Item({ item, onDecide }: { item: ChatItem; onDecide: (s: "approved" | "denied") => void }) {
  if (item.type === "user") {
    return (
      <div className="max-w-[86%] self-end rounded-2xl rounded-br-sm bg-accent px-4 py-2.5 text-on md:max-w-[80%]">{item.text}</div>
    );
  }
  if (item.type === "assistant") {
    return <div className="whitespace-pre-wrap">{item.text || <span className="text-muted">…</span>}</div>;
  }
  if (item.type === "tool") {
    return <ToolCard item={item} />;
  }
  return (
    <Card className="flex flex-col gap-2.5 border-accent-2 p-3.5">
      <div className="flex flex-wrap items-center gap-2.5">
        <Pill className="text-warn">approval needed</Pill>
        <span className="font-mono font-semibold">{item.tool}</span>
        <span className="text-xs text-muted md:ml-auto">{item.note}</span>
      </div>
      <div className="rounded-lg bg-code px-3 py-2.5 font-mono text-[12.5px] text-codefg">{item.diff}</div>
      {item.state === "pending" && (
        <div className="flex gap-2">
          <IconButton icon="check" label="Approve" tone="primary" wide className="flex-1 md:w-10 md:flex-none" onClick={() => onDecide("approved")} />
          <IconButton icon="x" label="Deny" tone="danger" wide className="flex-1 md:w-10 md:flex-none" onClick={() => onDecide("denied")} />
        </div>
      )}
      {item.state === "approved" && <div className="font-semibold text-ok">Approved · saved to MEMORY.md</div>}
      {item.state === "denied" && <div className="font-semibold text-err">Denied · the agent was told "Denied by user"</div>}
    </Card>
  );
}

function ToolCard({ item }: { item: Extract<ChatItem, { type: "tool" }> }) {
  const [open, setOpen] = useState(item.kind !== "search");
  return (
    <div className="overflow-hidden rounded-xl border border-line bg-surface">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
        className="flex min-h-11 w-full items-center gap-2.5 border-0 bg-transparent px-3.5 py-2 text-left"
      >
        <Pill>{item.name}</Pill>
        <span className={cx("min-w-0 flex-1 truncate font-semibold", item.kind !== "search" && "font-mono")}>{item.arg}</span>
        <span className={cx("hidden text-xs sm:inline", item.ok ? "font-semibold text-ok" : "text-muted")}>{item.summary}</span>
        <Icon name="chevron" size={14} />
      </button>
      {open && item.kind === "search" && (
        <div className="flex flex-col gap-2.5 border-t border-line bg-panel px-3.5 py-3">
          {item.body.map((line) => {
            const [title, url, snip] = line.split("|");
            return (
              <div key={url}>
                <div className="font-semibold text-accent">{title}</div>
                <div className="font-mono text-xs text-muted">{url}</div>
                <div className="text-[13px]">{snip}</div>
              </div>
            );
          })}
        </div>
      )}
      {open && item.kind === "fetch" && (
        <div className="border-t border-line bg-panel px-3.5 py-3 text-[13px]">
          <div className="mb-1.5 text-[11px] font-bold uppercase tracking-wider text-muted">Extracted text · untrusted content</div>
          <div>{item.body[0]}</div>
          <div className="mt-2 font-mono text-xs text-muted">{item.body[1]}</div>
        </div>
      )}
      {open && item.kind === "shell" && (
        <div className="bg-code px-3.5 py-3 font-mono text-[12.5px] leading-relaxed text-codefg">
          {item.body.map((line, i) => (
            <div key={i} className={i === 0 ? "text-muted" : line.startsWith("…") ? "mt-1.5 text-accent-2" : undefined}>
              {line}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function Terminal({ onClose }: { onClose: () => void }) {
  return (
    <section aria-label="Terminal" className="border-t border-line bg-[var(--dock)] text-[var(--dock-fg)]">
      <div className="flex items-center gap-2.5 px-4 py-1.5 text-xs">
        <span className="font-mono">/pty/main</span>
        <span className="opacity-70">workspace · bash</span>
        <IconButton icon="x" label="Close terminal" className="ml-auto border-transparent bg-transparent" onClick={onClose} />
      </div>
      <div className="px-4 pb-3.5 pt-1 font-mono text-[12.5px] leading-relaxed">
        <div>root@jammy-workspace:/workspace# export JAMMY_TEST=42</div>
        <div>root@jammy-workspace:/workspace# echo $JAMMY_TEST</div>
        <div>42</div>
        <div>
          root@jammy-workspace:/workspace# <span className="bg-[var(--dock-fg)] text-[var(--dock)]">&nbsp;</span>
        </div>
      </div>
    </section>
  );
}
