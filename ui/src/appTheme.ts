import { useSyncExternalStore } from "react";

// The colours a pinned app's page is given, so it sits on Jammy's background.
const names = ["bg", "surface", "fg", "muted", "line", "accent", "accent-2"];

function subscribe(changed: () => void) {
  const observer = new MutationObserver(changed);
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme", "data-flavour"] });
  return () => observer.disconnect();
}

// The message the app bridge reads, as a string so React can compare it.
function themeMessage(): string {
  const root = document.documentElement;
  const style = getComputedStyle(root);
  const theme: Record<string, string> = { scheme: root.dataset.theme === "light" ? "light" : "dark" };
  for (const name of names) theme[name] = style.getPropertyValue(`--${name}`).trim();
  return JSON.stringify({ jammyTheme: theme });
}

export function useAppTheme(): string {
  return useSyncExternalStore(subscribe, themeMessage);
}
