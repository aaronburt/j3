import { useEffect, useRef } from "react";
import { FitAddon } from "@xterm/addon-fit";
import { Terminal as XTerm } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { IconButton } from "./ui";
import type { Socket } from "./ws";

const ptyID = "main";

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

  useEffect(() => {
    const el = host.current;
    if (!el) return;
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
    const input = term.onData((data) => {
      if (!socket) return;
      socket.send({ type: "pty_input", id: ptyID, data: toBase64(encoder.encode(data)) });
    });
    const off = socket?.onEvent((event) => {
      if (event.type !== "pty_output" || event.id !== ptyID || typeof event.data !== "string") return;
      const bytes = fromBase64(event.data);
      if (bytes) term.write(bytes);
    });

    let lastCols = 0;
    let lastRows = 0;
    const sendResize = () => {
      if (!socket || term.cols < 1 || term.rows < 1) return;
      if (term.cols === lastCols && term.rows === lastRows) return;
      lastCols = term.cols;
      lastRows = term.rows;
      socket.send({ type: "pty_resize", id: ptyID, cols: term.cols, rows: term.rows });
    };

    socket?.send({ type: "pty_attach", id: ptyID });
    sendResize();

    const resize = () => {
      fit.fit();
      sendResize();
    };
    const observer = new ResizeObserver(resize);
    observer.observe(el);
    window.addEventListener("resize", resize);

    return () => {
      window.removeEventListener("resize", resize);
      observer.disconnect();
      input.dispose();
      off?.();
      socket?.send({ type: "pty_detach", id: ptyID });
      term.dispose();
    };
  }, [socket]);

  return (
    <section aria-label="Terminal" className="border-t border-line bg-[var(--dock)] text-[var(--dock-fg)]">
      <div className="flex items-center gap-2.5 px-4 py-1.5 text-xs">
        <span className="font-mono">/pty/main</span>
        <span className="opacity-70">workspace · bash</span>
        <IconButton icon="x" label="Close terminal" className="ml-auto border-transparent bg-transparent" onClick={onClose} />
      </div>
      <div ref={host} className="h-64 px-4 pb-3.5 pt-1" />
    </section>
  );
}
