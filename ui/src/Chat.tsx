import { useEffect, useEffectEvent, useRef, useState, type ReactElement, type ReactNode } from "react";
import {
  ApiError,
  getContextInfo,
  getSettings,
  isAudioAttachment,
  isHTMLAttachment,
  isImageAttachment,
  isPDFAttachment,
  deleteMessage,
  listMessages,
  listProviderModels,
  pinApp,
  synthesizeSpeechResponse,
  updateSession,
  uploadFile,
  uploadPreviewURL,
  type AttachmentJSON,
  type CardAnswer,
  type ChatItem,
  type MessageJSON,
  type ProviderModelJSON,
  type AppJSON,
  type SessionJSON,
  type SettingsJSON,
  type UploadJSON,
} from "./api";
import { stepsSummary, toolWords } from "./activity";
import { cardText, lockCards, settleCards } from "./cards";
import { Hello } from "./Hello";
import { useIntro } from "./intro";
import { Icon, Jar } from "./icons";
import { CopyButton, Markdown, useCopyFeedback } from "./markdown";
import { approvalSummary } from "./approvalSummary";
import { applyToolOutput, matchMentionCommands, matchSlashCommands, parseArguments, parseGoalCommand, secretPlaceholder, splitUserMessage, toChatItems, toolItem, upsertApproval, type ToolItem } from "./messages";
import { ReplyCard } from "./ReplyCard";
import { SecretForm } from "./SecretForm";
import { protectTokens, snapCaret, splitTokens } from "./secretTokens";
import type { ToolVisibility } from "./Settings";
import { Terminal } from "./Terminal";
import { clockTime, fullTime } from "./time";
import { cx } from "./ui";
import type { Socket } from "./ws";

type Props = {
  /** Empty on the greeting, before a chat exists; the first message then goes to onStart. */
  sessionId: string;
  session?: { provider: string; model: string };
  items: ChatItem[];
  setItems: (id: string, fn: (items: ChatItem[]) => ChatItem[]) => void;
  onSessionPatched: (session: SessionJSON) => void;
  socket: Socket | null;
  connected: boolean;
  terminalOpen: boolean;
  toggleTerminal: () => void;
  closeTerminal: () => void;
  recentSessions: { id: string; title: string }[];
  /** Pinned apps, which a suggestion on the greeting may show. */
  apps: AppJSON[];
  onOpenApp: (id: string) => void;
  onPickSession: (id: string) => void;
  toolVisibility: ToolVisibility;
  /** A prompt asked for from another screen, sent once its chat is ready. */
  queued: ({ sessionId: string } & FirstMessage) | null;
  onQueuedSent: () => void;
  /** Starts a chat with this first message. False means it could not, so the message is kept. */
  onStart: (first: FirstMessage, model: string) => Promise<boolean>;
  /** Shown above the message box in place of the messages, such as a goal. Its key says which one it is. */
  panel?: ReactElement;
  /** Runs after a message is sent from under a panel. */
  onSent?: () => void;
  placeholder?: string;
  /** Under the greeting. */
  below?: ReactNode;
  /** Said in an empty chat in place of the greeting. */
  emptyNote?: string;
};

export type FirstMessage = { text: string; files: UploadJSON[] };

type Totals = { tokensIn: number; tokensOut: number; cost: number };

const noTotals: Totals = { tokensIn: 0, tokensOut: 0, cost: 0 };
const noModels: ProviderModelJSON[] = [];

function approvalNote(tool: string): string {
  if (tool.startsWith("memory_")) return "writes to MEMORY.md · injected into every future prompt";
  if (tool === "skill_save") return "saves a skill · its index is injected into every prompt";
  if (tool === "web_fetch") return "fetches a URL the search did not return";
  if (tool === "web_screenshot") return "screenshots a URL the search did not return";
  if (tool === "browser_open") return "opens a URL the search did not return";
  if (tool === "browser_click") return "presses something on a live web page";
  if (tool === "browser_fill") return "the site can read what is typed as soon as it is typed";
  return "tool call needs approval";
}

function cancelPending(items: ChatItem[]): ChatItem[] {
  let changed = false;
  const next = items.map((item) => {
    if (item.type === "approval" && item.state === "pending") {
      changed = true;
      return { ...item, state: "cancelled" as const };
    }
    if (item.type === "user" && item.steering) {
      changed = true;
      return { ...item, steering: false };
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

export function Chat({
  sessionId,
  session: saved,
  items,
  setItems,
  onSessionPatched,
  socket,
  connected,
  terminalOpen,
  toggleTerminal,
  closeTerminal,
  recentSessions,
  apps,
  onOpenApp,
  onPickSession,
  toolVisibility,
  queued,
  onQueuedSent,
  onStart,
  panel,
  onSent,
  placeholder = "Ask Jammy anything, / for commands, @secret to add a key",
  below,
  emptyNote,
}: Props) {
  const showsPanel = Boolean(panel);
  const [draft, setDraft] = useState("");
  const [slashIndex, setSlashIndex] = useState(0);
  const [secretBar, setSecretBar] = useState(false);
  const pendingCaret = useRef<number | null>(null);
  const mirrorRef = useRef<HTMLDivElement>(null);
  const [secretNote, setSecretNote] = useState("");
  const [running, setRunning] = useState(false);
  const [error, setError] = useState("");
  const [historyTotals, setHistoryTotals] = useState<Totals>(noTotals);
  const [liveTotals, setLiveTotals] = useState<Totals>(noTotals);
  const [lastTokensIn, setLastTokensIn] = useState(0);
  const [reloadKey, setReloadKey] = useState(0);
  const localPrompts = useRef(0);
  const remoteTurn = useRef(false);
  const [loadedSession, setLoadedSession] = useState("");
  const [pickerOpen, setPickerOpen] = useState(false);
  const [settings, setSettings] = useState<SettingsJSON | null>(null);
  const [pickModel, setPickModel] = useState("");
  const [firstModel, setFirstModel] = useState("");
  const [starting, setStarting] = useState(false);
  const [pickError, setPickError] = useState("");
  const [picking, setPicking] = useState(false);
  const [fetchedModels, setFetchedModels] = useState<{ provider: string; models: ProviderModelJSON[] } | null>(null);
  const [modelsLoading, setModelsLoading] = useState(false);
  const [modelFilter, setModelFilter] = useState("");
  const [attachments, setAttachments] = useState<UploadJSON[]>([]);
  const [uploading, setUploading] = useState(0);
  const [uploadError, setUploadError] = useState("");
  const [dragging, setDragging] = useState(false);
  const [contextInfo, setContextInfo] = useState<{ key: string; limit: number; compact: number } | null>(null);
  const end = useRef<HTMLDivElement>(null);
  const scroller = useRef<HTMLDivElement>(null);
  const pickerRef = useRef<HTMLDivElement>(null);
  const modelMenuRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const sessionRef = useRef(sessionId);
  const toolItems = useRef(new Map<string, ToolItem>());
  const wasConnected = useRef(connected);
  const liveEventEpoch = useRef(0);
  // The session whose history is loaded on this connection. A turn is replayed
  // only on top of it, so one reconnect asks for one replay.
  const historyOf = useRef("");
  const reconnected = useRef(false);
  // Before a chat exists the picker shows what it will start with.
  const session = saved ?? (!sessionId && settings ? { provider: settings.default_provider, model: firstModel || settings.default_model } : undefined);
  const contextProvider = session?.provider ?? "";
  const contextModel = (pickerOpen && pickModel.trim()) || session?.model || "";
  const contextKey = contextProvider && contextModel ? `${contextProvider}\x00${contextModel}` : "";
  const activeContext = contextInfo && contextInfo.key === contextKey ? contextInfo : null;
  const context = activeContext && activeContext.limit > 0 ? Math.min(100, Math.round((lastTokensIn / activeContext.limit) * 100)) : 0;

  // State that belongs to one chat, one connection or one load of the history is
  // reset while rendering, so the old values are never painted against the new.
  const [seenSession, setSeenSession] = useState(sessionId);
  if (seenSession !== sessionId) {
    setSeenSession(sessionId);
    setPickerOpen(false);
    setPickError("");
    setAttachments([]);
    setUploadError("");
    setUploading(0);
    setFirstModel("");
  }
  const [seenConnected, setSeenConnected] = useState(connected);
  if (seenConnected !== connected) {
    setSeenConnected(connected);
    setRunning(false);
    if (connected) setReloadKey((k) => k + 1);
  }
  const historyKey = `${sessionId}\x00${reloadKey}`;
  const [seenHistory, setSeenHistory] = useState(historyKey);
  if (seenHistory !== historyKey) {
    setSeenHistory(historyKey);
    setRunning(false);
    setError("");
    setHistoryTotals(noTotals);
    setLiveTotals(noTotals);
    setLastTokensIn(0);
    setLoadedSession("");
  }

  useEffect(() => {
    if (!contextProvider || !contextModel) return;
    let cancel = false;
    const key = `${contextProvider}\x00${contextModel}`;
    getContextInfo(contextProvider, contextModel).then(
      (info) => {
        if (cancel) return;
        setContextInfo({ key, limit: info.context_limit, compact: info.compact_limit });
      },
      () => {},
    );
    return () => {
      cancel = true;
    };
  }, [contextProvider, contextModel]);

  useEffect(() => {
    let cancel = false;
    getSettings().then(
      (s) => {
        if (!cancel) setSettings(s);
      },
      () => {},
    );
    return () => {
      cancel = true;
    };
  }, [sessionId]);

  useEffect(() => {
    sessionRef.current = sessionId;
  }, [sessionId]);

  useEffect(() => {
    if (!pickerOpen) return;
    const onPointerDown = (e: PointerEvent) => {
      if (e.target instanceof Node && !pickerRef.current?.contains(e.target)) setPickerOpen(false);
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") setPickerOpen(false);
    };
    document.addEventListener("pointerdown", onPointerDown);
    document.addEventListener("keydown", onKeyDown);
    const frame = window.requestAnimationFrame(() => modelMenuRef.current?.querySelector<HTMLButtonElement>(".model-opt")?.focus());
    return () => {
      document.removeEventListener("pointerdown", onPointerDown);
      document.removeEventListener("keydown", onKeyDown);
      window.cancelAnimationFrame(frame);
    };
  }, [pickerOpen]);

  useEffect(() => {
    const el = inputRef.current;
    if (!el) return;
    el.style.height = "auto";
    el.style.height = `${Math.min(el.scrollHeight, 220)}px`;
    if (pendingCaret.current !== null) {
      el.setSelectionRange(pendingCaret.current, pendingCaret.current);
      pendingCaret.current = null;
    }
  }, [draft]);

  useEffect(() => {
    const block = (e: DragEvent) => {
      if (e.dataTransfer?.types.includes("Files")) e.preventDefault();
    };
    window.addEventListener("dragover", block);
    window.addEventListener("drop", block);
    return () => {
      window.removeEventListener("dragover", block);
      window.removeEventListener("drop", block);
    };
  }, []);

  useEffect(() => {
    end.current?.scrollIntoView({ block: "end" });
  }, [items, sessionId, showsPanel]);

  // A panel opens at its top, whatever was scrolled before it.
  const panelKey = panel?.key;
  useEffect(() => {
    if (panelKey) scroller.current?.scrollTo(0, 0);
  }, [panelKey]);

  useEffect(() => {
    const previous = wasConnected.current;
    wasConnected.current = connected;
    if (previous === connected || !connected) return;
    historyOf.current = "";
    reconnected.current = true;
  }, [connected]);

  useEffect(() => {
    toolItems.current.clear();
    historyOf.current = "";
    if (!sessionId) return;
    let cancel = false;
    const epochAtStart = liveEventEpoch.current;
    // After a reconnect what is on screen has a gap, so history wins over any
    // events that arrive while it loads; the replay brings those back.
    const replace = reconnected.current;
    reconnected.current = false;
    listMessages(sessionId).then(
      (rows) => {
        if (cancel) return;
        setHistoryTotals(sumTotals(rows));
        setLastTokensIn(lastAssistantTokensIn(rows));
        if (replace || liveEventEpoch.current === epochAtStart) {
          setItems(sessionId, () => toChatItems(rows));
        }
        historyOf.current = sessionId;
        setLoadedSession(sessionId);
      },
      (err: unknown) => {
        if (cancel) return;
        setError(err instanceof ApiError ? err.message : "Could not load conversation history.");
      },
    );
    return () => {
      cancel = true;
    };
  }, [sessionId, setItems, reloadKey]);

  const introReady = !showsPanel && !emptyNote && loadedSession === sessionId && items.length === 0;
  const intro = useIntro(introReady, sessionId);

  // Ask the server to replay a turn that is already streaming, e.g. one
  // started from another device, whenever this session or the link changes.
  useEffect(() => {
    if (!socket || !connected || !sessionId || loadedSession !== sessionId || historyOf.current !== sessionId) return;
    socket.send({ type: "session_watch", session_id: sessionId });
  }, [socket, connected, sessionId, loadedSession]);

  useEffect(() => {
    if (!socket) return;
    return socket.onEvent((event) => {
      if (!event.session_id || event.session_id !== sessionId) return;
      liveEventEpoch.current += 1;
      switch (event.type) {
        case "turn_started":
          setRunning(true);
          break;
        case "user_message": {
          if (localPrompts.current > 0) {
            localPrompts.current -= 1;
            break;
          }
          remoteTurn.current = true;
          const text = event.text ?? "";
          const answer = event.card_answer;
          setItems(sessionId, (xs) => [...settleCards(xs, answer), { type: "user", at: new Date().toISOString(), text, ...(answer ? { answer } : {}) }]);
          break;
        }
        case "token_delta": {
          const delta = event.text ?? "";
          if (!delta) break;
          setItems(sessionId, (xs) => {
            const last = xs[xs.length - 1];
            if (last && last.type === "assistant") {
              return [...xs.slice(0, -1), { ...last, text: last.text + delta }];
            }
            if (last && last.type === "user" && last.steering) {
              let i = xs.length - 1;
              while (i >= 0) {
                const prev = xs[i];
                if (prev.type !== "user" || !prev.steering) break;
                i--;
              }
              const prev = i >= 0 ? xs[i] : null;
              if (prev && prev.type === "assistant") {
                return [...xs.slice(0, i), { ...prev, text: prev.text + delta }, ...xs.slice(i + 1)];
              }
              return [...xs.slice(0, i + 1), { type: "assistant", at: new Date().toISOString(), text: delta }, ...xs.slice(i + 1)];
            }
            return [...xs, { type: "assistant", at: new Date().toISOString(), text: delta }];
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
          const card = event.card;
          if (card) {
            toolItems.current.delete(id);
            setItems(sessionId, (xs) => xs.map((x) => (x === current ? { type: "card", card } : x)));
            break;
          }
          const text = event.text ?? "";
          const updated = applyToolOutput(current, text);
          toolItems.current.set(id, updated);
          setItems(sessionId, (xs) => xs.map((x) => (x === current ? updated : x)));
          break;
        }
        case "approval_required": {
          const tool = event.name ?? "";
          const approval = {
            type: "approval" as const,
            tool,
            note: approvalNote(tool),
            diff: event.text ?? "",
            reason: event.reason,
            state: "pending" as const,
            toolCallId: event.tool_call_id ?? "",
          };
          setItems(sessionId, (xs) => upsertApproval(xs, approval));
          break;
        }
        case "approval_resolved": {
          const state = event.text === "approved" ? "approved" : "denied";
          const id = event.tool_call_id ?? "";
          setItems(sessionId, (xs) => {
            const next = xs.map((x): ChatItem => (x.type === "approval" && x.toolCallId === id && x.state === "pending" ? { ...x, state } : x));
            return state === "approved" ? lockCards(next) : next;
          });
          break;
        }
        case "cost_update": {
          setLiveTotals((t) => ({
            tokensIn: t.tokensIn + (event.tokens_in ?? 0),
            tokensOut: t.tokensOut + (event.tokens_out ?? 0),
            cost: t.cost + (event.cost_usd ?? 0),
          }));
          setLastTokensIn(event.tokens_in ?? 0);
          setItems(sessionId, (xs) => {
            const idx = [...xs].reverse().findIndex((x) => x.type === "assistant");
            if (idx < 0) return xs;
            const i = xs.length - 1 - idx;
            const item = xs[i];
            if (item.type !== "assistant") return xs;
            return [...xs.slice(0, i), { ...item, tokensIn: event.tokens_in, tokensOut: event.tokens_out, costUsd: event.cost_usd }, ...xs.slice(i + 1)];
          });
          break;
        }
        case "steer_applied": {
          setItems(sessionId, (xs) => {
            const idx = xs.findIndex((x) => x.type === "user" && x.steering);
            if (idx < 0) return xs;
            return xs.map((x, i) => (i === idx && x.type === "user" ? { ...x, steering: false } : x));
          });
          break;
        }
        case "messages_deleted":
          setReloadKey((k) => k + 1);
          break;
        case "turn_done":
          setRunning(false);
          setItems(sessionId, cancelPending);
          localPrompts.current = 0;
          // Reload so history is exact and every message carries its id
          // (needed to delete it), including turns another device drove.
          remoteTurn.current = false;
          setReloadKey((k) => k + 1);
          break;
        case "error":
          setError(event.text || "Something went wrong.");
          break;
      }
    });
  }, [socket, sessionId, setItems]);

  const removeMessages = (ids: number[]) => {
    if (!sessionId || ids.length === 0) return;
    const target = sessionId;
    Promise.all(ids.map((id) => deleteMessage(target, id))).then(
      () => setReloadKey((k) => k + 1),
      (err) => {
        setError(err instanceof ApiError ? err.message : "Could not delete the message.");
        setReloadKey((k) => k + 1);
      },
    );
  };

  const slashMatches = secretBar ? [] : [...matchSlashCommands(draft), ...matchMentionCommands(draft)];
  const slashSel = Math.min(slashIndex, Math.max(0, slashMatches.length - 1));
  const pickSlash = (name: string) => {
    if (name === "@secret") {
      setDraft("");
      setSlashIndex(0);
      setSecretBar(true);
      return;
    }
    setDraft(name + " ");
    setSlashIndex(0);
    inputRef.current?.focus();
  };

  const insertSecret = (name: string) => {
    const text = (draft && !/\s$/.test(draft) ? draft + " " : draft) + secretPlaceholder(name) + " ";
    pendingCaret.current = text.length;
    setDraft(text);
    inputRef.current?.focus();
  };

  const sendPrompt = (text: string, files: UploadJSON[]) => {
    if ((!text && files.length === 0) || !sessionId || !socket || !connected) return false;
    setSecretNote("");
    const steering = running;
    const sentAttachments: AttachmentJSON[] = files.map((f) => ({
      name: f.name,
      path: f.path,
      content_type: f.content_type,
    }));
    const goalTask = files.length === 0 ? parseGoalCommand(text) : null;
    const prompt = goalTask ?? (text || "Review only the file(s) attached to this message. Do not inspect or modify other workspace files unless I ask.");
    setError("");
    setRunning(true);
    localPrompts.current += 1;
    liveEventEpoch.current += 1;
    setItems(sessionId, (xs) => [
      ...settleCards(xs),
      {
        type: "user",
        text: prompt,
        attachments: sentAttachments.length > 0 ? sentAttachments : undefined,
        ...(steering ? { steering: true } : {}),
      },
    ]);
    socket.send({
      type: "prompt_send",
      session_id: sessionId,
      prompt,
      ...(goalTask && !steering ? { goal: true } : {}),
      ...(sentAttachments.length > 0 ? { attachments: sentAttachments } : {}),
    });
    return true;
  };

  const sendAnswer = (answer: CardAnswer, change: boolean) => {
    if (!sessionId || !socket || !connected) return false;
    const steering = running;
    setError("");
    setRunning(true);
    localPrompts.current += 1;
    liveEventEpoch.current += 1;
    setItems(sessionId, (xs) => [...settleCards(xs, answer), { type: "user", text: "", answer, ...(steering ? { steering: true } : {}) }]);
    socket.send({ type: "card_answer", session_id: sessionId, answer, change });
    return true;
  };

  const start = async () => {
    const first = { text: draft.trim(), files: attachments };
    if ((!first.text && first.files.length === 0) || starting) return;
    setStarting(true);
    setDraft("");
    const ok = await onStart(first, firstModel);
    if (!ok) setDraft((now) => now || first.text);
    setStarting(false);
  };

  const send = () => {
    if (uploading > 0) return;
    if (!sessionId) {
      void start();
      return;
    }
    if (!sendPrompt(draft.trim(), attachments)) return;
    setDraft("");
    setAttachments([]);
    setUploadError("");
    onSent?.();
  };

  const sendQueued = useEffectEvent((first: FirstMessage) => {
    if (sendPrompt(first.text, first.files)) onQueuedSent();
  });
  const ready = queued && queued.sessionId === sessionId && loadedSession === sessionId && connected ? queued : null;
  useEffect(() => {
    if (!ready) return;
    // After the render, so the chat's history is on screen before the message joins it.
    const timer = window.setTimeout(() => sendQueued(ready));
    return () => window.clearTimeout(timer);
  }, [ready]);

  const uploadFiles = async (files: File[]) => {
    if (files.length === 0) return;
    const target = sessionId;
    setUploadError("");
    setUploading((n) => n + files.length);
    for (const file of files) {
      try {
        const uploaded = await uploadFile(file);
        if (sessionRef.current !== target) continue;
        setAttachments((prev) =>
          prev.some((a) => a.path === uploaded.path) ? prev.map((a) => (a.path === uploaded.path ? uploaded : a)) : [...prev, uploaded],
        );
      } catch (err) {
        if (sessionRef.current === target) {
          setUploadError(err instanceof ApiError ? err.message : `Could not upload ${file.name}.`);
        }
      } finally {
        if (sessionRef.current === target) {
          setUploading((n) => Math.max(0, n - 1));
        }
      }
    }
  };

  const totals = {
    tokensIn: historyTotals.tokensIn + liveTotals.tokensIn,
    tokensOut: historyTotals.tokensOut + liveTotals.tokensOut,
    cost: historyTotals.cost + liveTotals.cost,
  };
  const stopMode = running && !draft.trim() && attachments.length === 0;
  const waiting = running && (items.length === 0 || items[items.length - 1].type === "user");

  const decide = (item: ChatItem, state: "approved" | "denied") => {
    if (item.type !== "approval" || item.state !== "pending" || !socket || !connected) return;
    setItems(sessionId, (xs) => xs.map((x) => (x === item ? { ...x, state } : x)));
    socket.send({ type: "approval_reply", tool_call_id: item.toolCallId, approve: state === "approved" });
  };

  const pendingApprovals = items.filter((x): x is Extract<ChatItem, { type: "approval" }> => x.type === "approval" && x.state === "pending");
  const pendingApproval = pendingApprovals.at(0);
  const hasPendingApproval = Boolean(pendingApproval);
  const approveOnShortcut = useEffectEvent((e: KeyboardEvent) => {
    if (!pendingApproval) return;
    e.preventDefault();
    decide(pendingApproval, "approved");
  });

  useEffect(() => {
    if (!hasPendingApproval) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (!(e.metaKey || e.ctrlKey) || e.key !== "Enter" || e.isComposing) return;
      approveOnShortcut(e);
    };
    window.addEventListener("keydown", onKeyDown, true);
    return () => window.removeEventListener("keydown", onKeyDown, true);
  }, [hasPendingApproval]);

  const fetchModels = (provider: string, refresh = false) => {
    if (!provider) return;
    setModelsLoading(true);
    listProviderModels(provider, refresh).then(
      (list) => {
        if (sessionRef.current !== sessionId) return;
        setFetchedModels({ provider, models: list });
      },
      () => {},
    ).finally(() => setModelsLoading(false));
  };

  const togglePicker = () => {
    if (pickerOpen) {
      setPickerOpen(false);
      return;
    }
    setPickModel(session?.model ?? "");
    setModelFilter("");
    setPickError("");
    setPickerOpen(true);
    getSettings().then(setSettings, (err: unknown) => {
      setPickError(err instanceof ApiError ? err.message : "Could not load providers.");
    });
    if (session?.provider) {
      fetchModels(session.provider, false);
    }
  };

  const applySessionModel = async () => {
    const model = pickModel.trim();
    if (!sessionId) {
      setFirstModel(model);
      setPickerOpen(false);
      return;
    }
    if (!model || picking) return;
    setPicking(true);
    setPickError("");
    try {
      const updated = await updateSession(sessionId, { model });
      onSessionPatched(updated);
      setPickerOpen(false);
    } catch (err) {
      setPickError(err instanceof ApiError ? err.message : "Could not update session model.");
    } finally {
      setPicking(false);
    }
  };

  const selectedProvider = settings?.providers.find((p) => p.name === session?.provider);
  const liveModels = fetchedModels && fetchedModels.provider === session?.provider ? fetchedModels.models : noModels;
  const modelMeta = new Map(liveModels.map((m) => [m.id, m]));
  const modelOptions = Array.from(
    new Set([...(selectedProvider?.models ?? []), ...liveModels.map((m) => m.id), ...(session?.model ? [session.model] : [])]),
  );
  const filteredModels = modelFilter.trim()
    ? modelOptions.filter((id) => {
        const q = modelFilter.trim().toLowerCase();
        const name = modelMeta.get(id)?.name?.toLowerCase() ?? "";
        return id.toLowerCase().includes(q) || name.includes(q);
      })
    : modelOptions;
  const audioOutEnabled = Boolean(settings?.media?.audio_out);
  const missingVision = attachments.some(isImageAttachment) && !settings?.media?.vision;
  const missingOCR = attachments.some(isPDFAttachment) && !settings?.media?.ocr;
  const missingAudioIn = attachments.some(isAudioAttachment) && !settings?.media?.audio_in;
  const rendered: ReactNode[] = [];
  for (let i = 0; i < items.length; ) {
    const item = items[i];
    if (item.type === "user" && item.answer) {
      i++;
      continue;
    }
    if (item.type === "user") {
      rendered.push(<UserBubble
          key={`user-${i}`}
          text={item.text}
          at={item.at}
          attachments={item.attachments}
          onDelete={!running && item.id !== undefined ? () => removeMessages([item.id as number]) : undefined}
        />);
      i++;
      continue;
    }
    const turn: ChatItem[] = [];
    let j = i;
    while (j < items.length && items[j].type !== "user") {
      turn.push(items[j]);
      j++;
    }
    rendered.push(
      <BotTurn
        key={`bot-${i}`}
        items={turn}
        active={running && j === items.length}
        last={j === items.length}
        model={session?.model}
        toolVisibility={toolVisibility}
        audioOutEnabled={audioOutEnabled}
        onDecide={decide}
        onAnswer={sendAnswer}
        onDelete={!running ? () => removeMessages(Array.from(new Set(turn.flatMap((x) => (x.type !== "approval" && x.id !== undefined ? [x.id] : [])))) ) : undefined}
      />,
    );
    i = j;
  }

  return (
    <>
      <div className="scroll" ref={scroller}>
        <div className={cx("column", showsPanel ? "is-panel" : items.length === 0 && !emptyNote && "is-empty")}>
          {panel}
          {!showsPanel && emptyNote && items.length === 0 && <p className="empty-note">{emptyNote}</p>}
          {!showsPanel && !emptyNote && items.length === 0 && (
            <section className="hello">
              <Hello
                intro={intro}
                level={sessionId ? "h2" : "h1"}
                apps={apps}
                onOpenApp={onOpenApp}
                onOpenChat={onPickSession}
                onIdea={(prompt) => {
                  setDraft(prompt);
                  window.requestAnimationFrame(() => inputRef.current?.focus());
                }}
              />
              {recentSessions.length > 0 && !intro.suggestions.some((s) => s.kind === "chat") && (
                <div className="resume">
                  <span className="eyebrow">Pick up where you left off</span>
                  <div className="list">
                    {recentSessions.map((s) => (
                      <button key={s.id} type="button" onClick={() => onPickSession(s.id)}>
                        {s.title}
                      </button>
                    ))}
                  </div>
                </div>
              )}
              {below}
            </section>
          )}
          {!showsPanel && rendered}
          {!showsPanel && waiting && (
            <div className="msg bot">
              <Jar className="think" />
              <div className="mbody">
                <div className="typing" aria-label="Jammy is thinking">
                  <i />
                  <i />
                  <i />
                </div>
              </div>
            </div>
          )}
          {error && (
            <div role="alert" className="err-card">
              {error}
            </div>
          )}
          {!showsPanel && <div ref={end} />}
        </div>
      </div>

      {terminalOpen && <Terminal socket={socket} onClose={closeTerminal} />}

      <div className="composer-shell">
        {pendingApproval && (
          <div className="approval-dock">
            <ApprovalCard key={pendingApproval.toolCallId} item={pendingApproval} onDecide={(s) => decide(pendingApproval, s)} />
            {pendingApprovals.length > 1 && <div className="approval-count">1 of {pendingApprovals.length} waiting</div>}
          </div>
        )}
        {secretBar && (
          <div className="slash-menu p-3" role="dialog" aria-label="Add secret">
            <SecretForm
              onCancel={() => setSecretBar(false)}
              onPick={(name) => {
                setSecretBar(false);
                insertSecret(name);
              }}
              onSaved={(name) => {
                setSecretBar(false);
                setSecretNote(`🔒 ${name} saved. It is hidden from the model; it sees only ${secretPlaceholder(name)}.`);
                insertSecret(name);
              }}
            />
          </div>
        )}
        {secretNote && (
          <div role="status" className="px-5 pb-1 text-[11px] text-muted">
            {secretNote}
          </div>
        )}
        {slashMatches.length > 0 && (
          <div className="slash-menu" role="listbox" aria-label="Commands">
            {slashMatches.map((cmd, i) => (
              <button
                key={cmd.name}
                type="button"
                role="option"
                aria-selected={i === slashSel}
                className={cx("slash-item", i === slashSel && "active")}
                onMouseDown={(e) => {
                  e.preventDefault();
                  pickSlash(cmd.name);
                }}
              >
                <span className="font-mono">{cmd.name}</span>
                <span className="text-muted">{cmd.hint}</span>
              </button>
            ))}
          </div>
        )}
        <div
          ref={pickerRef}
          className={cx("composer", running && "busy", dragging && "file-drop")}
          onDragOver={(e) => {
            if (e.dataTransfer.types.includes("Files")) {
              e.preventDefault();
              setDragging(true);
            }
          }}
          onDragLeave={(e) => {
            const rect = e.currentTarget.getBoundingClientRect();
            const inside = e.clientX >= rect.left && e.clientX <= rect.right && e.clientY >= rect.top && e.clientY <= rect.bottom;
            if (!inside) setDragging(false);
          }}
          onDrop={(e) => {
            e.preventDefault();
            setDragging(false);
            const files = Array.from(e.dataTransfer.files ?? []);
            if (files.length > 0) void uploadFiles(files);
          }}
        >
          {pickerOpen && (
            <div ref={modelMenuRef} className="model-menu" role="dialog" aria-label="Model and usage">
              <div className="flex items-center justify-between gap-2">
                <div className="eyebrow">Model</div>
                {session?.provider && (
                  <button
                    type="button"
                    className="text-[11px] font-semibold text-muted hover:text-ink disabled:opacity-50"
                    disabled={modelsLoading}
                    onClick={() => fetchModels(session.provider, true)}
                  >
                    {modelsLoading ? "Loading…" : "Refresh"}
                  </button>
                )}
              </div>
              {modelOptions.length > 8 && (
                <input
                  type="search"
                  value={modelFilter}
                  onChange={(e) => setModelFilter(e.target.value)}
                  placeholder={`Filter ${modelOptions.length} models…`}
                  className="mb-1.5 w-full rounded-lg border border-line bg-surface px-2.5 py-1.5 font-mono text-xs text-ink outline-none focus:border-accent"
                />
              )}
              <div className="model-list" role="radiogroup" aria-label="Model">
                {modelOptions.length === 0 && !modelsLoading && (
                  <p className="model-note">No models available. Add models in Settings or check your provider key.</p>
                )}
                {modelOptions.length === 0 && modelsLoading && <p className="model-note">Loading models from provider…</p>}
                {modelOptions.length > 0 && filteredModels.length === 0 && <p className="model-note">No matching models.</p>}
                {filteredModels.map((model) => {
                  const meta = modelMeta.get(model);
                  const badges: string[] = [];
                  if (meta?.context_length && meta.context_length > 0) {
                    badges.push(meta.context_length >= 1000 ? `${Math.round(meta.context_length / 1000)}k` : String(meta.context_length));
                  }
                  if (meta?.input_modalities?.includes("image")) badges.push("vision");
                  if (meta?.input_modalities?.includes("audio") || meta?.output_modalities?.includes("audio")) badges.push("audio");
                  if (meta?.supports_reasoning) badges.push("reasoning");
                  if (meta?.deprecated) badges.push("deprecated");
                  const tipParts: string[] = [];
                  if (meta?.name && meta.name !== model) tipParts.push(meta.name);
                  if (meta && ((meta.in_usd_per_mtok ?? 0) > 0 || (meta.out_usd_per_mtok ?? 0) > 0)) {
                    tipParts.push(`$${(meta.in_usd_per_mtok ?? 0).toFixed(2)}/$${(meta.out_usd_per_mtok ?? 0).toFixed(2)} per M tok`);
                  }
                  if (meta?.deprecated && meta.shutdown_date) tipParts.push(`Retires ${meta.shutdown_date}`);
                  return (
                    <button
                      key={model}
                      type="button"
                      role="radio"
                      aria-checked={pickModel === model}
                      title={tipParts.length > 0 ? tipParts.join(" · ") : undefined}
                      className="model-opt"
                      onClick={() => {
                        setPickModel(model);
                        setPickError("");
                      }}
                    >
                      <span className="flex min-w-0 flex-1 items-center gap-1.5">
                        <span className={cx("n truncate", meta?.deprecated && "line-through opacity-60")}>{model}</span>
                        {badges.length > 0 && (
                          <span className="flex shrink-0 items-center gap-1">
                            {badges.map((b) => (
                              <span
                                key={b}
                                className={cx(
                                  "rounded px-1 py-px font-mono text-[9px] uppercase tracking-wide",
                                  b === "deprecated" ? "bg-err/15 text-err" : "bg-black/10 text-muted",
                                )}
                              >
                                {b}
                              </span>
                            ))}
                          </span>
                        )}
                      </span>
                      {pickModel === model && <Icon name="check" size={14} />}
                    </button>
                  );
                })}
              </div>
              {pickError && (
                <p role="alert" className="model-note err">
                  {pickError}
                </p>
              )}
              <div className="model-usage">
                <div className="model-usage-head">
                  <span className="eyebrow">Usage</span>
                  <b>{activeContext ? `${context}%` : "—"}</b>
                </div>
                <div className="model-usage-bar" aria-hidden="true">
                  <i style={{ width: `${activeContext ? Math.max(context, lastTokensIn > 0 ? 2 : 0) : 0}%` }} />
                </div>
                <dl className="model-usage-rows">
                  <div>
                    <dt>Context tokens</dt>
                    <dd>
                      {lastTokensIn.toLocaleString()} / {activeContext ? activeContext.limit.toLocaleString() : "—"}
                    </dd>
                  </div>
                  <div>
                    <dt>Compacts at</dt>
                    <dd>{activeContext ? activeContext.compact.toLocaleString() : "—"}</dd>
                  </div>
                  <div>
                    <dt>Session tokens</dt>
                    <dd>{(totals.tokensIn + totals.tokensOut).toLocaleString()}</dd>
                  </div>
                  <div>
                    <dt>Cost</dt>
                    <dd>${totals.cost.toFixed(4)}</dd>
                  </div>
                </dl>
              </div>
              <div className="model-actions">
                <button type="button" className="btn" disabled={picking} onClick={() => setPickerOpen(false)}>
                  Cancel
                </button>
                <button
                  type="button"
                  className="btn primary"
                  disabled={picking || !pickModel.trim() || modelOptions.length === 0}
                  onClick={() => void applySessionModel()}
                >
                  {picking ? "Saving…" : "Apply"}
                </button>
              </div>
            </div>
          )}
          <div className="inner">
            <input
              ref={fileInputRef}
              type="file"
              multiple
              className="hidden"
              onChange={(e) => {
                const files = Array.from(e.target.files ?? []);
                e.target.value = "";
                if (files.length > 0) void uploadFiles(files);
              }}
            />
            {(attachments.length > 0 || uploading > 0) && (
              <div className="refs flex-wrap">
                {attachments.map((file) => {
                  const previewUrl = uploadPreviewURL(file.path);
                  const img = isImageAttachment(file) && previewUrl;
                  const aud = isAudioAttachment(file) && previewUrl;
                  return (
                    <span className="ref items-center gap-2" key={file.path}>
                      {img ? (
                        <img src={previewUrl} alt={file.name} className="h-9 w-9 rounded object-cover" />
                      ) : aud ? (
                        <audio controls preload="metadata" src={previewUrl} className="h-7 max-w-[180px]" />
                      ) : (
                        <i>
                          <Icon name="attach" size={12} />
                        </i>
                      )}
                      <b>{file.name}</b>
                      <button
                        type="button"
                        className="x"
                        aria-label={`Remove ${file.name}`}
                        onClick={() => setAttachments((prev) => prev.filter((x) => x.path !== file.path))}
                      >
                        <Icon name="x" size={12} />
                      </button>
                    </span>
                  );
                })}
                {uploading > 0 && (
                  <span className="ref loading">
                    <b>Uploading…</b>
                  </span>
                )}
              </div>
            )}
            {(missingVision || missingOCR || missingAudioIn) && (
              <div className="file-status text-xs text-muted">
                {[
                  missingVision ? "vision model" : "",
                  missingOCR ? "OCR model" : "",
                  missingAudioIn ? "audio input model" : "",
                ]
                  .filter(Boolean)
                  .join(", ")}{" "}
                not configured — file(s) will be attached by path only (configure in Settings → Media models).
              </div>
            )}
            {uploadError && (
              <div role="alert" className="file-status">
                {uploadError}
              </div>
            )}
            <div className="rich-input">
              <div ref={mirrorRef} className="rich-mirror" aria-hidden="true">
                {splitTokens(draft).map((seg, i) =>
                  seg.token ? (
                    <span key={i} className="secret-token">
                      {seg.text}
                    </span>
                  ) : (
                    <span key={i}>{seg.text}</span>
                  ),
                )}
                {"\u200b"}
              </div>
            <textarea
              ref={inputRef}
              id="msg"
              rows={1}
              value={draft}
              onScroll={(e) => {
                if (mirrorRef.current) mirrorRef.current.scrollTop = e.currentTarget.scrollTop;
              }}
              onSelect={(e) => {
                const el = e.currentTarget;
                if (el.selectionStart !== el.selectionEnd) return;
                const snapped = snapCaret(el.value, el.selectionStart);
                if (snapped !== el.selectionStart) el.setSelectionRange(snapped, snapped);
              }}
              onChange={(e) => {
                const next = e.target.value;
                const fixed = protectTokens(draft, next);
                if (fixed.text !== next) pendingCaret.current = fixed.caret;
                setDraft(fixed.text);
              }}
              onKeyDown={(e) => {
                if (slashMatches.length > 0) {
                  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                    e.preventDefault();
                    const step = e.key === "ArrowDown" ? 1 : -1;
                    setSlashIndex((slashSel + step + slashMatches.length) % slashMatches.length);
                    return;
                  }
                  if (e.key === "Tab" || (e.key === "Enter" && !e.shiftKey)) {
                    e.preventDefault();
                    pickSlash(slashMatches[slashSel].name);
                    return;
                  }
                }
                if (e.key === "Enter" && !e.shiftKey && !e.metaKey && !e.ctrlKey) {
                  e.preventDefault();
                  send();
                }
              }}
              onPaste={(e) => {
                const files = Array.from(e.clipboardData.files ?? []);
                if (files.length > 0) {
                  e.preventDefault();
                  void uploadFiles(files);
                }
              }}
              placeholder={running ? "Steer the running turn, or type / for commands" : placeholder}
              aria-label="Message Jammy"
            />
            </div>
            <div className="bar">
              <button
                type="button"
                className="icon-btn attach-file"
                aria-label="Attach files"
                title="Attach files"
                disabled={uploading > 0}
                onClick={() => fileInputRef.current?.click()}
              >
                <Icon name="attach" size={20} />
              </button>
              <button
                type="button"
                className="icon-btn attach-file"
                aria-label="Terminal"
                title="Terminal"
                aria-pressed={terminalOpen}
                onClick={toggleTerminal}
              >
                <Icon name="terminal" size={20} />
              </button>
              <div className="composer-controls">
                <div className="moods">
                  <button
                    type="button"
                    className="mood-model named"
                    aria-haspopup="dialog"
                    aria-expanded={pickerOpen}
                    onClick={togglePicker}
                    title="Model and usage"
                  >
                    <span className="mood-icon">
                      <Icon name="auto" size={14} />
                    </span>
                    <span className="mood-label">{session ? session.model : "Model"}</span>
                  </button>
                </div>
              </div>
              <button
                type="button"
                className="send"
                aria-label={stopMode ? "Stop" : running ? "Steer" : "Send"}
                title={stopMode ? "Stop" : running ? "Steer" : "Send"}
                disabled={stopMode ? !socket : (!draft.trim() && attachments.length === 0) || uploading > 0 || starting || !socket || !connected}
                onClick={stopMode ? () => socket?.send({ type: "turn_cancel", session_id: sessionId }) : send}
              >
                <Icon name={stopMode ? "stop" : "arrowUp"} size={stopMode ? 16 : 20} />
              </button>
            </div>
          </div>
        </div>
      </div>
    </>
  );
}

function toolRisk(tool: string, diff: string): { label: string; cls: string } {
  if (tool === "shell_exec") {
    if (/(^|[;&|]\s*)(rm\s+-rf|sudo|mkfs|dd\s+if=|shutdown|reboot)/i.test(diff)) return { label: "High risk", cls: "risk-high" };
    return { label: "Shell", cls: "risk-medium" };
  }
  if (tool === "apt_install") return { label: "Install", cls: "risk-medium" };
  if (tool === "web_fetch" || tool === "browser_open") return { label: "Network", cls: "risk-check" };
  if (tool === "browser_click" || tool === "browser_fill") return { label: "Web action", cls: "risk-medium" };
  if (tool === "file_write" || tool === "file_patch" || tool.startsWith("memory_") || tool === "skill_save") {
    return { label: "Write", cls: "risk-medium" };
  }
  return { label: "Review", cls: "risk-low" };
}

function ApprovalCard({ item, onDecide }: { item: Extract<ChatItem, { type: "approval" }>; onDecide: (s: "approved" | "denied") => void }) {
  const risk = toolRisk(item.tool, item.diff);
  const summary = approvalSummary(item.tool, item.diff);
  const high = risk.cls === "risk-high";
  const [open, setOpen] = useState(summary.open || high || !!item.reason);
  const pending = item.state === "pending";
  return (
    <div className="approval-card compact">
      <div className="approval-line">
        <button type="button" className="approval-toggle" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
          <Icon name="chevronRight" size={12} className="chev" />
          <span>
            <b>{pending ? `${summary.title}?` : summary.title}</b> <span className="detail">{summary.detail}</span>
          </span>
        </button>
        {high && <span className={cx("risk", risk.cls)}>{risk.label}</span>}
        {pending && (
          <div className="approval-actions">
            <button type="button" className="btn danger" onClick={() => onDecide("denied")}>
              Don't allow
            </button>
            <button type="button" className="btn primary" title="Allow once (Ctrl/⌘+Enter)" onClick={() => onDecide("approved")}>
              Allow once
            </button>
          </div>
        )}
        {item.state === "approved" && <span className="approval-outcome text-ok">Approved</span>}
        {item.state === "denied" && <span className="approval-outcome text-err">Denied</span>}
        {item.state === "cancelled" && <span className="approval-outcome text-muted">Cancelled</span>}
      </div>
      {open && (
        <div className="approval-body">
          <div className="row">
            <code>{item.tool}</code>
            {!high && <span className={cx("risk", risk.cls)}>{risk.label}</span>}
          </div>
          <p>{item.note}</p>
          {item.reason && (
            <p className="approval-reason">
              <b>Classifier:</b> {item.reason}
            </p>
          )}
          <pre>{item.diff}</pre>
          {item.state === "denied" && <p>The agent was told "Denied by user".</p>}
          {item.state === "cancelled" && <p>This approval is no longer active.</p>}
        </div>
      )}
    </div>
  );
}

function ToolGroup({
  items,
  active,
  visibility,
  onDecide,
}: {
  items: ChatItem[];
  active: boolean;
  visibility: ToolVisibility;
  onDecide: (item: ChatItem, s: "approved" | "denied") => void;
}) {
  const pending = items.some((x) => x.type === "approval" && x.state === "pending");
  const [open, setOpen] = useState(visibility === "always" || active || pending);
  const [elapsed, setElapsed] = useState<number | null>(null);
  const [toggled, setToggled] = useState(false);
  const buttonRef = useRef<HTMLButtonElement>(null);
  // Times each run of the group; the duration is recorded when it ends.
  useEffect(() => {
    if (!active) return;
    const started = performance.now();
    return () => setElapsed(performance.now() - started);
  }, [active]);
  const [seen, setSeen] = useState({ active, pending, visibility });
  if (seen.active !== active || seen.pending !== pending || seen.visibility !== visibility) {
    setSeen({ active, pending, visibility });
    const started = active && (!seen.active || seen.visibility !== visibility);
    const asked = pending && !seen.pending;
    const pinned = visibility === "always" && seen.visibility !== "always";
    if (started || asked || pinned) setOpen(true);
    else if (seen.active && !active && visibility === "auto" && !toggled) setOpen(false);
  }
  const toolItems = items.filter((x): x is Extract<ChatItem, { type: "tool" }> => x.type === "tool");
  const failed = toolItems.filter((x) => x.ok === false).length;
  const current = toolItems.at(-1);
  const summary = stepsSummary(toolItems.map((x) => x.name));
  const label = pending
    ? "Waiting for you"
    : active
      ? `${current ? toolWords(current.name).doing : "Working"}…`
      : failed > 0
        ? `${summary} (${failed} didn't work)`
        : summary;
  const lastToolIndex = items.reduce((last, item, idx) => (item.type === "tool" ? idx : last), -1);
  return (
    <>
      <button
        ref={buttonRef}
        type="button"
        className={cx("tools", open && "open", active && "running")}
        aria-expanded={open}
        title={toolItems.length > 2 ? toolItems.map((x) => toolWords(x.name).done).join(", ") : undefined}
        onClick={() => {
          const next = !open;
          setToggled(true);
          setOpen(next);
          if (next) window.requestAnimationFrame(() => buttonRef.current?.scrollIntoView({ block: "start", behavior: "smooth" }));
        }}
      >
        {active && !pending ? (
          <span className="ring" aria-hidden="true" />
        ) : !pending ? (
          <Icon name={failed > 0 ? "x" : "check"} size={14} className={failed > 0 ? "step-failed" : "step-done"} />
        ) : null}
        <span className="sum">{label}</span>
        {!active && elapsed !== null && <span className="dur">{elapsed < 100 ? "<0.1s" : `${(elapsed / 1000).toFixed(1)}s`}</span>}
        <Icon name="chevron" size={14} className="chev" />
      </button>
      <div className="calls">
        {items.map((item, idx) => {
          if (item.type === "approval") return item.state === "pending" ? null : <ApprovalCard key={idx} item={item} onDecide={(s) => onDecide(item, s)} />;
          if (item.type === "tool") return <ToolCard key={idx} item={item} running={active && !pending && idx === lastToolIndex} unfinished={active && idx === lastToolIndex && item.ok === undefined} />;
          return null;
        })}
      </div>
    </>
  );
}

function AttachedMedia({ attachments }: { attachments: AttachmentJSON[] }) {
  const [expanded, setExpanded] = useState<AttachmentJSON | null>(null);
  return (
    <div className="parts flex flex-col gap-2">
      {attachments.map((att) => {
        const url = uploadPreviewURL(att.path);
        if (!url) return null;
        if (isImageAttachment(att)) {
          return (
            <button
              key={att.path}
              type="button"
              title="Expand"
              aria-label={`Expand ${att.name}`}
              onClick={() => setExpanded(att)}
              className="block w-fit max-w-full cursor-zoom-in"
            >
              <img src={url} alt={att.name} className="max-h-96 max-w-full rounded-lg border border-black/10" />
            </button>
          );
        }
        if (isHTMLAttachment(att)) {
          return (
            <div key={att.path} className="flex flex-col gap-1">
              <AutoSizeFrame src={url} title={att.name} />
              <div className="flex gap-3 text-xs opacity-75">
                <button type="button" onClick={() => setExpanded(att)}>
                  Expand
                </button>
                <a href={url} target="_blank" rel="noreferrer">
                  Open in a new tab
                </a>
                <PinButton att={att} />
              </div>
            </div>
          );
        }
        return null;
      })}
      {expanded && <AttachmentLightbox att={expanded} onClose={() => setExpanded(null)} />}
    </div>
  );
}

// PinButton keeps an HTML attachment as an app; the server announces the new
// app to every connected screen.
function PinButton({ att }: { att: AttachmentJSON }) {
  const [state, setState] = useState<"idle" | "busy" | "done">("idle");
  const [error, setError] = useState("");
  const pin = () => {
    setState("busy");
    setError("");
    // Stored names carry a random prefix and an extension; neither belongs in the app's name.
    const name = att.name.replace(/^[0-9a-f]{8}-/, "").replace(/\.html?$/i, "").replace(/[-_]+/g, " ").trim() || "App";
    pinApp(name, att.path).then(
      () => setState("done"),
      (err: unknown) => {
        setState("idle");
        setError(err instanceof ApiError ? err.message : "Could not pin.");
      },
    );
  };
  return (
    <>
      <button type="button" onClick={pin} disabled={state !== "idle"}>
        {state === "done" ? "Pinned to Apps" : "Pin as app"}
      </button>
      {error && <span className="text-err">{error}</span>}
    </>
  );
}

// AutoSizeFrame shows a sandboxed HTML attachment at its content height (the
// server appends a script reporting it when ?embed=1), capped at 85% of the
// viewport so very tall pages scroll inside the frame instead.
function AutoSizeFrame({ src, title }: { src: string; title: string }) {
  const ref = useRef<HTMLIFrameElement>(null);
  const [height, setHeight] = useState(384);
  useEffect(() => {
    const onMsg = (e: MessageEvent) => {
      if (e.source !== ref.current?.contentWindow) return;
      const h = (e.data as { jammyFrameHeight?: unknown } | null)?.jammyFrameHeight;
      if (typeof h === "number" && Number.isFinite(h) && h > 0) setHeight(Math.ceil(h));
    };
    window.addEventListener("message", onMsg);
    return () => window.removeEventListener("message", onMsg);
  }, []);
  return (
    <iframe
      ref={ref}
      src={`${src}?embed=1`}
      title={title}
      sandbox="allow-scripts"
      referrerPolicy="no-referrer"
      style={{ height: Math.max(120, height), maxHeight: "85vh" }}
      className="w-full rounded-lg border border-black/10 bg-white"
    />
  );
}

function AttachmentLightbox({ att, onClose }: { att: AttachmentJSON; onClose: () => void }) {
  const url = uploadPreviewURL(att.path);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    const prev = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      window.removeEventListener("keydown", onKey);
      document.body.style.overflow = prev;
    };
  }, [onClose]);
  if (!url) return null;
  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={att.name}
      className="fixed inset-0 z-[100] flex flex-col bg-black/85 pt-[env(safe-area-inset-top)] pb-[env(safe-area-inset-bottom)]"
      onClick={onClose}
    >
      <div className="flex shrink-0 items-center gap-3 px-3 py-2 text-sm text-white" onClick={(e) => e.stopPropagation()}>
        <span className="min-w-0 flex-1 truncate">{att.name}</span>
        <a href={url} target="_blank" rel="noreferrer" className="shrink-0 underline">
          New tab
        </a>
        <button type="button" aria-label="Close" title="Close" onClick={onClose} className="shrink-0 p-2">
          <Icon name="x" size={20} />
        </button>
      </div>
      <div className="flex min-h-0 flex-1 items-center justify-center p-[2.5vmin]" onClick={onClose}>
        {isImageAttachment(att) ? (
          <img
            src={url}
            alt={att.name}
            onClick={(e) => e.stopPropagation()}
            className="h-full w-full object-contain"
          />
        ) : (
          <iframe
            src={url}
            title={att.name}
            sandbox="allow-scripts"
            referrerPolicy="no-referrer"
            onClick={(e) => e.stopPropagation()}
            className="h-full w-full rounded-lg bg-white"
          />
        )}
      </div>
    </div>
  );
}

function UserBubble({ text, at, attachments, onDelete }: { text: string; at?: string; attachments?: AttachmentJSON[]; onDelete?: () => void }) {
  const { display, notes } = splitUserMessage(text);
  const shownText = display || (notes.length > 0 || (attachments?.length ?? 0) > 0 ? "" : text);
  return (
    <div className="msg user">
      <div className="bubble flex flex-col gap-2">
        {attachments && attachments.length > 0 && (
          <div className="flex flex-wrap gap-2">
            {attachments.map((att) => {
              const url = uploadPreviewURL(att.path);
              if (isImageAttachment(att) && url) {
                return (
                  <a
                    key={att.path}
                    href={url}
                    target="_blank"
                    rel="noreferrer"
                    title={att.name}
                    className="block overflow-hidden rounded-lg border border-black/10"
                  >
                    <img src={url} alt={att.name} className="max-h-48 max-w-[260px] object-cover" />
                  </a>
                );
              }
              if (isAudioAttachment(att) && url) {
                return (
                  <div key={att.path} className="flex flex-col gap-1">
                    <span className="text-[11px] opacity-75">{att.name}</span>
                    <audio controls preload="metadata" src={url} className="h-8 max-w-[260px]" />
                  </div>
                );
              }
              return (
                <span key={att.path} className="inline-flex items-center gap-1 rounded bg-black/10 px-2 py-0.5 text-xs">
                  <Icon name="attach" size={12} />
                  {att.name}
                </span>
              );
            })}
          </div>
        )}
        {shownText && <div>{shownText}</div>}
        {notes.length > 0 && (
          <details className="text-xs opacity-80">
            <summary className="cursor-pointer select-none">
              {notes.length === 1 ? `Media context (${notes[0].kind})` : `Media context (${notes.length})`}
            </summary>
            <div className="mt-1 flex flex-col gap-1.5 whitespace-pre-wrap rounded bg-black/10 p-2 font-mono text-[11px]">
              {notes.map((n, idx) => (
                <div key={idx}>
                  <div className="font-bold opacity-75">{n.source || n.kind}</div>
                  <div>{n.text}</div>
                </div>
              ))}
            </div>
          </details>
        )}
      </div>
      {(onDelete || at) && (
        <div className="user-actions">
          {at && <time className="user-time" dateTime={at} title={fullTime(at)}>{clockTime(at)}</time>}
          {onDelete && <DeleteButton onConfirm={onDelete} />}
        </div>
      )}
    </div>
  );
}

// Two-step delete: the first click arms the button, the second confirms.
function DeleteButton({ onConfirm }: { onConfirm: () => void }) {
  const [armed, setArmed] = useState(false);
  useEffect(() => {
    if (!armed) return;
    const t = window.setTimeout(() => setArmed(false), 3000);
    return () => window.clearTimeout(t);
  }, [armed]);
  return (
    <button
      type="button"
      className={cx("del", armed && "confirm")}
      aria-label={armed ? "Confirm delete" : "Delete message"}
      title={armed ? "Click again to delete" : "Delete message"}
      onClick={() => {
        if (armed) onConfirm();
        else setArmed(true);
      }}
    >
      <Icon name="trash" size={14} />
      {armed && <span>Delete?</span>}
    </button>
  );
}

function preparePlayer(current: HTMLAudioElement | null, onEnded: () => void, onError: () => void): HTMLAudioElement {
  const audio = current ?? new Audio();
  audio.onended = onEnded;
  audio.onerror = onError;
  return audio;
}

function SpeakButton({ text }: { text: string }) {
  const [state, setState] = useState<"idle" | "loading" | "playing">("idle");
  const [error, setError] = useState("");
  const audioRef = useRef<HTMLAudioElement | null>(null);
  const urlRef = useRef<string | null>(null);
  const cachedTextRef = useRef("");

  useEffect(() => {
    return () => {
      if (audioRef.current) {
        audioRef.current.pause();
        audioRef.current = null;
      }
      if (urlRef.current) {
        URL.revokeObjectURL(urlRef.current);
        urlRef.current = null;
      }
    };
  }, []);

  const stop = () => {
    if (audioRef.current) {
      audioRef.current.pause();
      audioRef.current.currentTime = 0;
    }
    setState("idle");
  };

  const toggle = async () => {
    if (state === "playing") {
      stop();
      return;
    }
    if (state === "loading" || !text.trim()) return;
    setError("");
    try {
      let url = cachedTextRef.current === text ? urlRef.current : null;
      // Reset on every play: a streamed reply swaps in its own onended below.
      const audio = preparePlayer(
        audioRef.current,
        () => setState("idle"),
        () => {
          setState("idle");
          setError("Playback failed");
        },
      );
      audioRef.current = audio;
      if (url) {
        audio.src = url;
        await audio.play();
        setState("playing");
        return;
      }

      setState("loading");
      const res = await synthesizeSpeechResponse(text);
      const canStream =
        typeof MediaSource !== "undefined" &&
        MediaSource.isTypeSupported("audio/mpeg") &&
        res.body !== null;
      if (!canStream) {
        const blob = await res.blob();
        if (urlRef.current) URL.revokeObjectURL(urlRef.current);
        url = URL.createObjectURL(blob);
        urlRef.current = url;
        cachedTextRef.current = text;
        audio.src = url;
        await audio.play();
        setState("playing");
        return;
      }

      const ms = new MediaSource();
      const streamUrl = URL.createObjectURL(ms);
      if (urlRef.current) URL.revokeObjectURL(urlRef.current);
      urlRef.current = streamUrl;
      cachedTextRef.current = "";
      audio.src = streamUrl;
      setState("playing");
      await new Promise<void>((resolve, reject) => {
        ms.addEventListener("sourceopen", () => resolve(), { once: true });
        ms.addEventListener("error", () => reject(new Error("MediaSource error")), { once: true });
      });
      const sb = ms.addSourceBuffer("audio/mpeg");
      const reader = res.body!.getReader();
      const parts: Uint8Array<ArrayBuffer>[] = [];
      let startedPlay = false;
      const waitUpdate = () =>
        new Promise<void>((resolve, reject) => {
          if (!sb.updating) {
            resolve();
            return;
          }
          sb.addEventListener("updateend", () => resolve(), { once: true });
          sb.addEventListener("error", () => reject(new Error("SourceBuffer error")), { once: true });
        });
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        if (!value || value.byteLength === 0) continue;
        parts.push(new Uint8Array(value));
        await waitUpdate();
        sb.appendBuffer(value);
        if (!startedPlay) {
          startedPlay = true;
          void audio.play().catch(() => {});
        }
      }
      await waitUpdate();
      if (ms.readyState === "open") ms.endOfStream();
      if (parts.length > 0) {
        const cachedBlob = new Blob(parts, { type: "audio/mpeg" });
        const replayUrl = URL.createObjectURL(cachedBlob);
        audio.onended = () => {
          setState("idle");
          if (urlRef.current === streamUrl) {
            urlRef.current = replayUrl;
            cachedTextRef.current = text;
            URL.revokeObjectURL(streamUrl);
          } else {
            URL.revokeObjectURL(replayUrl);
          }
        };
      }
    } catch (err) {
      setState("idle");
      setError(err instanceof ApiError ? err.message : "Could not synthesize speech");
    }
  };

  return (
    <>
      <button
        type="button"
        className="inline-flex items-center gap-1"
        aria-label={state === "playing" ? "Stop audio" : "Listen to reply"}
        title={error || (state === "playing" ? "Stop" : "Listen")}
        disabled={state === "loading"}
        onClick={() => void toggle()}
      >
        <Icon name={state === "playing" ? "stop" : "play"} size={12} />
        {state === "loading" ? "Loading…" : state === "playing" ? "Stop" : "Listen"}
      </button>
      {error && <span className="text-[11px] text-err">{error}</span>}
    </>
  );
}

function BotTurn({
  items,
  active,
  last,
  model,
  toolVisibility,
  audioOutEnabled,
  onDecide,
  onAnswer,
  onDelete,
}: {
  items: ChatItem[];
  active: boolean;
  last: boolean;
  model?: string;
  toolVisibility: ToolVisibility;
  audioOutEnabled: boolean;
  onDecide: (item: ChatItem, s: "approved" | "denied") => void;
  onAnswer: (answer: CardAnswer, change: boolean) => boolean;
  onDelete?: () => void;
}) {
  const [showMeta, setShowMeta] = useState(false);
  const lastItem = items[items.length - 1];
  const streamingIndex = active && lastItem?.type === "assistant" ? items.length - 1 : -1;
  const assistantItems = items.filter((x): x is Extract<ChatItem, { type: "assistant" }> => x.type === "assistant" && x.text !== "");
  const copyValue = items.flatMap((x) => (x.type === "assistant" && x.text !== "" ? [x.text] : x.type === "card" ? [cardText(x.card)] : [])).join("\n\n");
  let tokensIn = 0;
  let tokensOut = 0;
  let cost = 0;
  let hasStats = false;
  for (const item of items) {
    if (item.type !== "assistant") continue;
    if (item.tokensIn !== undefined || item.tokensOut !== undefined) hasStats = true;
    tokensIn += item.tokensIn ?? 0;
    tokensOut += item.tokensOut ?? 0;
    cost += item.costUsd ?? 0;
  }
  const statLabel = `${tokensIn + tokensOut} tokens · $${cost.toFixed(4)}`;
  const pending = items.some((x) => x.type === "approval" && x.state === "pending");
  const jarClass = active ? (pending ? "think" : lastItem?.type === "assistant" ? "write" : "tool") : "";
  const body: ReactNode[] = [];
  for (let i = 0; i < items.length; ) {
    const item = items[i];
    if (item.type === "tool" || item.type === "approval") {
      const group: ChatItem[] = [];
      let j = i;
      while (j < items.length && (items[j].type === "tool" || items[j].type === "approval")) {
        group.push(items[j]);
        j++;
      }
      if (toolVisibility !== "hidden") {
        body.push(
          <ToolGroup
            key={`tools-${i}`}
            items={group}
            active={active && j === items.length}
            visibility={toolVisibility}
            onDecide={onDecide}
          />,
        );
      }
      group.forEach((entry, k) => {
        if (entry.type === "tool" && entry.attachments?.length) {
          body.push(<AttachedMedia key={`media-${i + k}`} attachments={entry.attachments} />);
        }
      });
      i = j;
      continue;
    }
    if (item.type === "card") {
      body.push(<ReplyCard key={`card-${item.card.id}`} card={item.card} onAnswer={onAnswer} />);
    }
    if (item.type === "assistant") {
      const streaming = i === streamingIndex;
      body.push(
        <div className="parts" key={`text-${i}`}>
          <Markdown text={item.text} />
          {streaming && <span className="stream-caret" aria-hidden="true" />}
        </div>,
      );
    }
    i++;
  }
  const botAt = assistantItems.length > 0 ? assistantItems[assistantItems.length - 1].at : undefined;
  if (copyValue || hasStats) {
    body.push(
      <div className={cx("foot", showMeta && "show-meta")} key="foot">
        <CopyButton text={copyValue} />
        {audioOutEnabled && !active && copyValue && <SpeakButton text={copyValue} />}
        {onDelete && !active && <DeleteButton onConfirm={onDelete} />}
        {model && <span className="by">{model}</span>}
        {botAt && <time className="by" dateTime={botAt} title={fullTime(botAt)}>{clockTime(botAt)}</time>}
        {hasStats && (
          <>
            <button
              type="button"
              className="meta-toggle"
              aria-expanded={showMeta}
              aria-label="Message details"
              onClick={() => setShowMeta((v) => !v)}
            >
              {showMeta ? "Hide" : "Details"}
            </button>
            <span className="stats">{statLabel}</span>
          </>
        )}
      </div>,
    );
  }
  return (
    <div className={cx("msg bot", last && "last")}>
      <Jar className={jarClass} />
      <div className="mbody">{body}</div>
    </div>
  );
}

function stripExitMarker(lines: string[]): string[] {
  const out = lines.filter((line) => !/^\[exit -?\d+\]$/.test(line.trim()));
  while (out.length > 0 && out[out.length - 1] === "") out.pop();
  return out;
}

function toolCommand(item: ToolItem): string {
  if (item.name === "shell_exec") return item.arg || "(empty command)";
  if (item.kind === "search") return `web_search ${JSON.stringify(item.arg)}`;
  if (item.kind === "fetch") return `web_fetch ${item.arg}`;
  return item.arg ? `${item.name} ${item.arg}` : item.name;
}

function toolStatus(item: ToolItem): string {
  if (!item.summary || item.summary.length > 24) return "";
  if (item.kind === "shell" && !/^\[exit -?\d+\]$/.test(item.summary)) return "";
  return item.summary;
}

function terminalOutput(item: ToolItem): string {
  if (item.kind === "search") {
    return (item.results ?? []).map((result, i) => `${i + 1}. ${result.title}\n   ${result.url}\n   ${result.snippet}`).join("\n");
  }
  if (item.kind === "fetch") {
    return [item.body[0] ?? "", item.body[1] ? `source: ${item.body[1]}` : ""].filter(Boolean).join("\n");
  }
  return stripExitMarker(item.body).join("\n");
}

// The one line shown for a closed call.
function toolBrief(item: ToolItem): string {
  let text = item.arg;
  if (text.startsWith("{")) {
    const args = parseArguments(text);
    const named = args && [args.name, args.title, args.path, args.url, args.query].find((v) => typeof v === "string" && v !== "");
    if (typeof named === "string") text = named;
  }
  return text.split("\n")[0];
}

function ToolCard({ item, running, unfinished }: { item: ToolItem; running?: boolean; unfinished?: boolean }) {
  const [open, setOpen] = useState(false);
  const { label, copy } = useCopyFeedback();
  const command = toolCommand(item);
  const status = toolStatus(item);
  const output = terminalOutput(item);
  const transcript = output ? `$ ${command}\n${output}` : item.summary ? `$ ${command}\n${item.summary}` : `$ ${command}`;
  const results = item.results ?? [];
  const fetched = item.body[0] ?? "";
  const source = item.body[1] ?? "";
  return (
    <div>
      <button type="button" className="tool-row" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
        <Icon name="chevronRight" size={12} className="chev" />
        <b title={item.name}>{toolWords(item.name)[unfinished ? "doing" : "done"]}</b>
        <span className="brief">{toolBrief(item)}</span>
        {running && <span className="ring" aria-hidden="true" />}
        {item.ok === false && <span className="failed">{status || "failed"}</span>}
      </button>
      {open && (
        <div className="codeblock tool-term">
          <button type="button" className="term-copy" title="Copy command and output" aria-label="Copy command and output" onClick={() => void copy(transcript)}>
            {label}
          </button>
          <pre><code>
            <span className="term-cmd"><span className="term-prompt">$</span> {command}</span>
            {item.kind === "search" ? (
              results.length > 0 ? (
                <>
                  {results.map((result, i) => (
                    <span className="term-result" key={i}>
                      <span className="term-result-head">
                        <span className="term-index">{i + 1}.</span> {result.title}
                      </span>
                      <span className="term-result-url">{result.url}</span>
                      <span className="term-result-snippet">{result.snippet}</span>
                    </span>
                  ))}
                  {running && <span className="term-cursor" aria-hidden="true" />}
                </>
              ) : running ? (
                <span className="term-cursor" aria-hidden="true" />
              ) : (
                <span className="term-muted">{item.summary || "no results"}</span>
              )
            ) : item.kind === "fetch" ? (
              <>
                {fetched && <span className="term-note"># extracted text · untrusted content</span>}
                {fetched && <span className="term-output">{fetched}</span>}
                {source && <span className="term-source">source: {source}</span>}
                {running && <span className="term-cursor" aria-hidden="true" />}
                {!fetched && !running && <span className="term-muted">{item.summary || "(no text)"}</span>}
              </>
            ) : (
              <>
                {output && <span className="term-output">{output}</span>}
                {running && <span className="term-cursor" aria-hidden="true" />}
                {!output && !running && <span className="term-muted">(no output)</span>}
              </>
            )}
          </code></pre>
        </div>
      )}
    </div>
  );
}
