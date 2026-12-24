import { useCallback, useEffect, useRef, useState, type IframeHTMLAttributes, type RefObject } from "react";
import { ApiError, appPageURL, saveAppState, type AppJSON } from "./api";
import { appBridgeValue, appHeight, createSaver, maxCardHeight } from "./appBridge";
import { useAppTheme } from "./appTheme";

type FrameProps = { app: AppJSON; frameRef?: RefObject<HTMLIFrameElement | null> } & IframeHTMLAttributes<HTMLIFrameElement>;

// An app's page in its sandbox. The theme goes in the frame's name so the
// first paint has it, and by message when it changes afterwards.
export function AppFrame({ app, frameRef, ...rest }: FrameProps) {
  const theme = useAppTheme();
  const [first] = useState(theme);
  const own = useRef<HTMLIFrameElement>(null);
  const ref = frameRef ?? own;
  const send = () => ref.current?.contentWindow?.postMessage(JSON.parse(theme), "*");
  useEffect(() => {
    ref.current?.contentWindow?.postMessage(JSON.parse(theme), "*");
  }, [theme, ref]);
  return (
    <iframe
      {...rest}
      ref={ref}
      name={first}
      onLoad={send}
      src={appPageURL(app.id, app.rev)}
      sandbox="allow-scripts"
      referrerPolicy="no-referrer"
    />
  );
}

/**
 * Stores what a frame's page asks to keep. `load` goes into the frame's key: when
 * something else has saved since the page loaded, it is loaded again instead of
 * being saved over.
 */
export function useAppSaving(id: string, frame: RefObject<HTMLIFrameElement | null>) {
  const [error, setError] = useState("");
  const [load, setLoad] = useState(0);

  useEffect(() => {
    let base: number | undefined;
    let stale = false;
    const save = createSaver(
      async (state) => {
        if (stale) return;
        base = await saveAppState(id, state, base);
      },
      (err) => {
        if (err instanceof ApiError && err.status === 409) {
          stale = true;
          setError("This app changed somewhere else, so it was loaded again.");
          setLoad((n) => n + 1);
        } else {
          setError(err instanceof ApiError ? err.message : "Could not save what you changed.");
        }
      },
    );
    const onMessage = (e: MessageEvent) => {
      // The frame has an opaque origin, so identify it by its window.
      if (!frame.current || e.source !== frame.current.contentWindow) return;
      const value = appBridgeValue(e.data);
      if (value === null) return;
      if (value.error !== undefined) setError(value.error);
      else {
        base ??= value.rev;
        save(value.state);
      }
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [id, frame, load]);

  return { error, setError, load };
}

/** The app's own page at half size. Nothing listens to its messages here, so it can never save. */
function AppPicture({ app, onOpen }: { app: AppJSON; onOpen: () => void }) {
  // A shortcut for a pointer; the card's own button is what a keyboard reaches.
  return (
    <div className="app-picture" aria-hidden="true" onClick={onOpen}>
      <AppFrame app={app} title={`Preview of ${app.name}`} loading="lazy" scrolling="no" tabIndex={-1} />
    </div>
  );
}

/** A simple app, used where it is. One that turns out too tall is shown as a picture, to be opened. */
function LiveApp({ app, onOpen }: { app: AppJSON; onOpen: () => void }) {
  const frame = useRef<HTMLIFrameElement>(null);
  const [height, setHeight] = useState(0);
  const { error, load } = useAppSaving(app.id, frame);
  const onHeight = useCallback((e: MessageEvent) => {
    if (!frame.current || e.source !== frame.current.contentWindow) return;
    const next = appHeight(e.data);
    if (next !== null) setHeight(next);
  }, []);
  useEffect(() => {
    window.addEventListener("message", onHeight);
    return () => window.removeEventListener("message", onHeight);
  }, [onHeight]);

  if (height > maxCardHeight) return <AppPicture app={app} onOpen={onOpen} />;
  return (
    <>
      <AppFrame key={load} app={app} frameRef={frame} title={app.name} className="app-live" style={{ height: height || 120 }} />
      {error && (
        <div role="alert" className="app-live-error">
          {error}
        </div>
      )}
    </>
  );
}

/** What an app's card shows of it. */
export function AppBody({ app, onOpen }: { app: AppJSON; onOpen: () => void }) {
  return app.card ? <LiveApp key={app.rev} app={app} onOpen={onOpen} /> : <AppPicture key={app.rev} app={app} onOpen={onOpen} />;
}
