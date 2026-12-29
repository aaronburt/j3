import { useEffect, useRef, useState } from "react";
import { ApiError, isHTMLAttachment, isImageAttachment, pinApp, uploadPreviewURL, type AttachmentJSON } from "./api";
import { Icon } from "./icons";

export function AttachedMedia({ attachments }: { attachments: AttachmentJSON[] }) {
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
