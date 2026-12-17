import { useEffect, useRef, useState } from "react";
import { listMessages, type ChatItem, type MessageJSON } from "./api";
import { Icon } from "./icons";
import { outputOk, outputSummary, toChatItems, toolItem, type ToolItem } from "./messages";
import { Terminal } from "./Terminal";
import { Card, IconButton, Pill, cx, inputClass } from "./ui";
import type { Socket } from "./ws";

type Props = {
  sessionId: string;
  session?: { provider: string; model: string };
  items: ChatItem[];
  setItems: (id: string, fn: (items: ChatItem[]) => ChatItem[]) => void;
  socket: Socket | null;
  connected: boolean;
  terminalOpen: boolean;
  closeTerminal: () => void;
};

type Totals = { tokensIn: number; tokensOut: number; cost: number };

const noTotals: Totals = { tokensIn: 0, tokensOut: 0, cost: 0 };

function approvalNote(tool: string): string {
  if (tool.startsWith("memory_")) return "writes to MEMORY.md · injected into every future prompt";
  if (tool === "skill_save") return "saves a skill · its index is injected into every prompt";
  if (tool === "web_fetch") return "fetches a URL the search did not return";
  return "tool call needs approval";
}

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

function sumTotals(rows: { tokens_in: number; tokens_out: number; cost_usd: number }[]): Totals {
  let tokensIn = 0;
  let tokensOut = 0;
  let cost = 0;
  for (const row of rows) {
    tokensIn += row.tokens_in;
    tokensOut += row.tokens_out;
    cost += row.cost_usd;
  }
  return { tokensIn, tokensOut, cost };
}

function lastAssistantTokensIn(rows: MessageJSON[]): number {
  for (let i = rows.length - 1; i >= 0; i--) {
    if (rows[i].role === "assistant") return rows[i].tokens_in;
  }
  return 0;
}

export function Chat({ sessionId, session, items, setItems, socket, connected, terminalOpen, closeTerminal }: Props) {
  const [draft, setDraft] = useState("");
  const [running, setRunning] = useState(false);
  const [error, setError] = useState("");
  const [historyTotals, setHistoryTotals] = useState<Totals>(noTotals);
  const [liveTotals, setLiveTotals] = useState<Totals>(noTotals);
  const [lastTokensIn, setLastTokensIn] = useState(0);
  const [reloadKey, setReloadKey] = useState(0);
  const end = useRef<HTMLDivElement>(null);
  const toolItems = useRef(new Map<string, ToolItem>());
  const wasConnected = useRef(connected);

  useEffect(() => {
    end.current?.scrollIntoView({ block: "end" });
  }, [items, sessionId]);

  useEffect(() => {
    const previous = wasConnected.current;
    wasConnected.current = connected;
    if (previous === connected) return;
    setRunning(false);
    setReloadKey((k) => k + 1);
  }, [connected]);

  useEffect(() => {
    toolItems.current.clear();
    setRunning(false);
    setError("");
    setHistoryTotals(noTotals);
    setLiveTotals(noTotals);
    setLastTokensIn(0);
    if (!sessionId) return;
    let cancel = false;
    listMessages(sessionId).then(
      (rows) => {
        if (cancel) return;
        setHistoryTotals(sumTotals(rows));
        setLastTokensIn(lastAssistantTokensIn(rows));
        setItems(sessionId, () => toChatItems(rows));
      },
      () => {
        if (!cancel) setItems(sessionId, () => []);
      },
    );
    return () => {
      cancel = true;
    };
  }, [sessionId, setItems, reloadKey]);

  useEffect(() => {
    if (!socket) return;
    return socket.onEvent((event) => {
      if (!event.session_id || event.session_id !== sessionId) return;
      switch (event.type) {
        case "token_delta": {
          const delta = event.text ?? "";
          if (!delta) break;
          setItems(sessionId, (xs) => {
            const last = xs[xs.length - 1];
            if (last && last.type === "assistant") {
              return [...xs.slice(0, -1), { ...last, text: last.text + delta }];
            }
            return [...xs, { type: "assistant", text: delta }];
          });
          break;
        }
        case "tool_start": {
          const item = toolItem(event.name ?? "", event.arguments ?? "");
          if (event.tool_call_id) {
            toolItems.current.set(event.tool_call_id, item);
          }
          setItems(sessionId, (xs) => [...xs, item]);
          break;
        }
        case "tool_output": {
          const id = event.tool_call_id ?? "";
          const current = toolItems.current.get(id);
          if (!current) break;
          const text = event.text ?? "";
          const updated: ToolItem = {
            ...current,
            body: text.split("\n"),
            ok: outputOk(text),
            summary: outputSummary(current.kind, text),
          };
          toolItems.current.set(id, updated);
          setItems(sessionId, (xs) => xs.map((x) => (x === current ? updated : x)));
          break;
        }
        case "approval_required": {
          const tool = event.name ?? "";
          const approval: ChatItem = {
            type: "approval",
            tool,
            note: approvalNote(tool),
            diff: event.text ?? "",
            state: "pending",
            toolCallId: event.tool_call_id ?? "",
          };
          setItems(sessionId, (xs) => [...xs, approval]);
          break;
        }
        case "cost_update": {
          setLiveTotals((t) => ({
            tokensIn: t.tokensIn + (event.tokens_in ?? 0),
            tokensOut: t.tokensOut + (event.tokens_out ?? 0),
            cost: t.cost + (event.cost_usd ?? 0),
          }));
          setLastTokensIn(event.tokens_in ?? 0);
          break;
        }
        case "turn_done":
          setRunning(false);
          setItems(sessionId, cancelPending);
          break;
        case "error":
          setError(event.text || "Something went wrong.");
          setRunning(false);
          setItems(sessionId, cancelPending);
          break;
      }
    });
  }, [socket, sessionId, setItems]);

  const send = () => {
    const text = draft.trim();
    if (!text || !sessionId || running || !socket || !connected) return;
    setDraft("");
    setError("");
    setRunning(true);
    setItems(sessionId, (xs) => [...xs, { type: "user", text }]);
    socket.send({ type: "prompt_send", session_id: sessionId, prompt: text });
  };

  const totals = {
    tokensIn: historyTotals.tokensIn + liveTotals.tokensIn,
    tokensOut: historyTotals.tokensOut + liveTotals.tokensOut,
    cost: historyTotals.cost + liveTotals.cost,
  };
  const context = Math.min(100, Math.round((lastTokensIn / 128000) * 100));
  const waiting = running && (items.length === 0 || items[items.length - 1].type === "user");

  const decide = (item: ChatItem, state: "approved" | "denied") => {
    if (item.type !== "approval" || item.state !== "pending" || !socket || !connected) return;
    setItems(sessionId, (xs) => xs.map((x) => (x === item ? { ...x, state } : x)));
    socket.send({ type: "approval_reply", tool_call_id: item.toolCallId, approve: state === "approved" });
  };

  return (
    <>
      <div className="min-h-0 flex-1 overflow-auto p-4 md:p-6">
        <div className="mx-auto flex w-full max-w-[820px] flex-col gap-4">
          {items.map((item, i) => (
            <Item key={i} item={item} onDecide={(s) => decide(item, s)} />
          ))}
          {waiting && (
            <div className="whitespace-pre-wrap">
              <span className="text-muted">…</span>
            </div>
          )}
          {error && <div className="whitespace-pre-wrap text-err">{error}</div>}
          <div ref={end} />
        </div>
      </div>

      {terminalOpen && <Terminal socket={socket} onClose={closeTerminal} />}

      <div className="border-t border-line bg-surface px-4 pb-4 pt-3 md:px-6">
        <div className="mx-auto flex max-w-[820px] flex-col gap-2">
          <div className="flex flex-wrap items-center gap-3">
            <button
              type="button"
              aria-haspopup="listbox"
              className="inline-flex items-center gap-1.5 rounded-[10px] border border-line bg-surface px-3 py-1 font-mono text-xs font-semibold"
            >
              {session ? `${session.provider} / ${session.model}` : ""}
              <Icon name="chevron" size={12} />
            </button>
            <div className="ml-auto flex items-center gap-2.5 text-xs text-muted">
              <div role="img" aria-label={`Context ${context} percent used`} className="h-1.5 w-24 overflow-hidden rounded-full bg-line">
                <div className="h-full bg-accent" style={{ width: `${context}%` }} />
              </div>
              <span>
                {totals.tokensIn + totals.tokensOut} tokens · ${totals.cost.toFixed(4)}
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
                if (e.key === "Enter" && !e.shiftKey) {
                  e.preventDefault();
                  send();
                }
              }}
              placeholder="Message Jammy"
              className={cx(inputClass, "h-11 min-h-11 flex-1 resize-none")}
            />
            {running ? (
              <IconButton icon="stop" label="Stop" tone="danger" size={44} onClick={() => socket?.send({ type: "turn_cancel" })} />
            ) : (
              <IconButton icon="send" label="Send" tone="primary" size={44} onClick={send} />
            )}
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
        <Pill className={item.state === "cancelled" ? "text-muted" : "text-warn"}>
          {item.state === "cancelled" ? "approval cancelled" : "approval needed"}
        </Pill>
        <span className="font-mono font-semibold">{item.tool}</span>
        <span className="text-xs text-muted md:ml-auto">{item.note}</span>
      </div>
      <div className="whitespace-pre-wrap break-words rounded-lg bg-code px-3 py-2.5 font-mono text-[12.5px] text-codefg">{item.diff}</div>
      {item.state === "pending" && (
        <div className="flex gap-2">
          <IconButton icon="check" label="Approve" tone="primary" wide className="flex-1 md:w-10 md:flex-none" onClick={() => onDecide("approved")} />
          <IconButton icon="x" label="Deny" tone="danger" wide className="flex-1 md:w-10 md:flex-none" onClick={() => onDecide("denied")} />
        </div>
      )}
      {item.state === "approved" && <div className="font-semibold text-ok">Approved</div>}
      {item.state === "denied" && <div className="font-semibold text-err">Denied · the agent was told "Denied by user"</div>}
      {item.state === "cancelled" && <div className="font-semibold text-muted">Cancelled · this approval is no longer active</div>}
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
