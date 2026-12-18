import { useEffect, useRef, useState } from "react";
import { FitAddon } from "@xterm/addon-fit";
import { Terminal as XTerm } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { IconButton, cx } from "./ui";
import type { Socket } from "./ws";

const ptyID = "main";

type TerminalStatus = "connecting" | "attached" | "exited" | "disconnected" | "error";

const statusLabels: Record<TerminalStatus, string> = {
  connecting: "connecting…",
  attached: "workspace · bash",
  exited: "session exited",
  disconnected: "disconnected",
  error: "terminal error",
};

function cssColor(variable: string, fallback: string): string {
  const value = getComputedStyle(document.documentElement).getPropertyValue(variable).trim();
  if (!value) return fallback;
  const canvas = document.createElement("canvas");
  canvas.width = 1;
  canvas.height = 1;
  const ctx = canvas.getContext("2d");
  if (!ctx) return fallback;
  ctx.fillStyle = fallback;
  ctx.fillStyle = value;
  ctx.fillRect(0, 0, 1, 1);
  const [r, g, b] = ctx.getImageData(0, 0, 1, 1).data;
  return `#${[r, g, b].map((n) => n.toString(16).padStart(2, "0")).join("")}`;
}

function toBase64(bytes: Uint8Array): string {
  let binary = "";
  for (const byte of bytes) {
    binary += String.fromCharCode(byte);
  }
  return btoa(binary);
}

function fromBase64(data: string): Uint8Array | null {
  try {
    const binary = atob(data);
    const bytes = new Uint8Array(binary.length);
    for (let i = 0; i < binary.length; i += 1) {
      bytes[i] = binary.charCodeAt(i);
    }
    return bytes;
  } catch {
    return null;
  }
}

export function Terminal({ socket, onClose }: { socket: Socket | null; onClose: () => void }) {
  const host = useRef<HTMLDivElement>(null);
  const reconnect = useRef<() => void>(() => {});
  const [status, setStatus] = useState<TerminalStatus>("connecting");
  const [error, setError] = useState("");

  useEffect(() => {
    const el = host.current;
    if (!el) return;
    setStatus("connecting");
    setError("");
    const term = new XTerm({
      cursorBlink: true,
      fontFamily: "ui-monospace, SFMono-Regular, Menlo, Consolas, monospace",
      fontSize: 12.5,
      theme: {
        background: cssColor("--dock", "#111111"),
        foreground: cssColor("--dock-fg", "#eeeeee"),
      },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(el);
    fit.fit();

    const encoder = new TextEncoder();
    let active = false;
    let lastCols = 0;
    let lastRows = 0;

    const sendResize = (force: boolean) => {
      if (!active || !socket || socket.status !== "open" || term.cols < 1 || term.rows < 1) return;
      if (!force && term.cols === lastCols && term.rows === lastRows) return;
      lastCols = term.cols;
      lastRows = term.rows;
      socket.send({ type: "pty_resize", id: ptyID, cols: term.cols, rows: term.rows });
    };

    const attach = () => {
      if (!socket || socket.status !== "open") return;
      setError("");
      setStatus("connecting");
      active = true;
      term.reset();
      fit.fit();
      socket.send({ type: "pty_attach", id: ptyID });
      lastCols = 0;
      lastRows = 0;
      sendResize(true);
    };
    reconnect.current = attach;

    const input = term.onData((data) => {
      if (!active || !socket || socket.status !== "open") return;
      socket.send({ type: "pty_input", id: ptyID, data: toBase64(encoder.encode(data)) });
    });
    const offEvent = socket?.onEvent((event) => {
      if (event.type === "pty_output") {
        if (event.id !== ptyID || !active || typeof event.data !== "string") return;
        const bytes = fromBase64(event.data);
        if (bytes) {
          setStatus((current) => (current === "connecting" ? "attached" : current));
          term.write(bytes);
        }
        return;
      }
      if (event.type === "pty_exit") {
        if (event.id !== ptyID) return;
        active = false;
        setStatus("exited");
        return;
      }
      if (event.type === "error" && !event.session_id) {
        setError(event.text || "terminal error");
        setStatus("error");
      }
    });
    const offStatus = socket?.onStatus((next) => {
      if (next === "closed") {
        active = false;
        setStatus("disconnected");
        return;
      }
      attach();
    });

    if (socket && socket.status === "open") attach();

    const resize = () => {
      fit.fit();
      sendResize(false);
    };
    const observer = new ResizeObserver(resize);
    observer.observe(el);
    window.addEventListener("resize", resize);

    return () => {
      window.removeEventListener("resize", resize);
      observer.disconnect();
      input.dispose();
      offEvent?.();
      offStatus?.();
      reconnect.current = () => {};
      if (socket && socket.status === "open") socket.send({ type: "pty_detach", id: ptyID });
      term.dispose();
    };
  }, [socket]);

  const retryable = status === "exited" || status === "error";

  return (
    <section aria-label="Terminal" className="border-t border-line bg-[var(--dock)] text-[var(--dock-fg)]">
      <div className="flex flex-wrap items-center gap-2 px-4 py-1.5 text-xs">
        <span className="font-mono">/pty/main</span>
        <span className={cx(status === "error" ? "text-err" : "opacity-70")}>{statusLabels[status]}</span>
        {error && <span className="min-w-0 truncate text-err">{error}</span>}
        <div className="ml-auto flex items-center gap-2">
          {retryable && socket?.status === "open" && (
            <button
              type="button"
              className="rounded-md border border-line px-2 py-0.5 text-xs"
              onClick={() => reconnect.current()}
            >
              Reconnect
            </button>
          )}
          <IconButton icon="x" label="Close terminal" className="border-transparent bg-transparent" onClick={onClose} />
        </div>
      </div>
      <div ref={host} className="h-48 px-4 pb-3.5 pt-1 sm:h-64" />
    </section>
  );
}
