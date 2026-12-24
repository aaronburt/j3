// The narrow bridge between a pinned app's sandboxed page and the server: the
// page may only ask for one JSON value to be kept as its own saved data.

export const maxAppStateBytes = 64 * 1024;

/** `rev` is the revision of the saved data the page loaded with. */
export type BridgeValue = { state: unknown; rev?: number; error?: undefined } | { state?: undefined; rev?: undefined; error: string };

// appBridgeValue reads a message from the app frame; null means ignore it.
export function appBridgeValue(data: unknown): BridgeValue | null {
  if (data === null || typeof data !== "object" || !("jammyState" in data)) return null;
  let json: string | undefined;
  try {
    json = JSON.stringify((data as { jammyState: unknown }).jammyState);
  } catch {
    return { error: "This app tried to save something that is not JSON." };
  }
  if (json === undefined) return { error: "This app tried to save something that is not JSON." };
  if (new TextEncoder().encode(json).length > maxAppStateBytes) return { error: "This app has too much data to save (over 64 KB)." };
  const rev = (data as { jammyRev?: unknown }).jammyRev;
  return { state: JSON.parse(json) as unknown, rev: typeof rev === "number" ? rev : undefined };
}

/** The tallest a simple app may be on its card. A taller one has to be opened. */
export const maxCardHeight = 400;

// appHeight reads how tall the page says it is; null means ignore the message.
export function appHeight(data: unknown): number | null {
  if (data === null || typeof data !== "object" || !("jammyHeight" in data)) return null;
  const height = (data as { jammyHeight: unknown }).jammyHeight;
  return typeof height === "number" && Number.isFinite(height) && height > 0 ? Math.ceil(height) : null;
}

// createSaver sends one save at a time and only the newest waiting value, so a
// chatty page cannot queue requests or have an older value land last.
export function createSaver(send: (state: unknown) => Promise<void>, onError: (err: unknown) => void) {
  let waiting: { state: unknown } | null = null;
  let busy = false;
  const flush = async () => {
    if (busy) return;
    busy = true;
    while (waiting) {
      const { state } = waiting;
      waiting = null;
      try {
        await send(state);
      } catch (err) {
        onError(err);
      }
    }
    busy = false;
  };
  return (state: unknown) => {
    waiting = { state };
    void flush();
  };
}
