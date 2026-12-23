import { useSyncExternalStore } from "react";

// The same width jammy.css switches to the phone layout at.
const query = "(min-width: 761px)";

function subscribe(onChange: () => void): () => void {
  const media = window.matchMedia(query);
  media.addEventListener("change", onChange);
  return () => media.removeEventListener("change", onChange);
}

/** Whether there is room for the sidebar and a column beside it. */
export function useWide(): boolean {
  return useSyncExternalStore(subscribe, () => window.matchMedia(query).matches);
}
