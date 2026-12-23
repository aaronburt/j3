import type { ReactNode } from "react";
import type { Page } from "./api";

const tabs: { page: Page; label: string }[] = [
  { page: "settings", label: "General" },
  { page: "brain", label: "Memory" },
  { page: "activity", label: "Activity" },
];

/** The pages that Settings holds. Network is a filter of Activity. */
export const settingsPages: Page[] = ["settings", "brain", "activity", "network"];

export function SettingsFrame({ page, onNavigate, children }: { page: Page; onNavigate: (page: Page) => void; children: ReactNode }) {
  const current = page === "network" ? "activity" : page;
  return (
    <div className="screen screen-settings">
      <header className="screen-head">
        <h1>Settings</h1>
      </header>
      <nav aria-label="Settings" className="filters settings-tabs">
        {tabs.map((t) => (
          <button key={t.page} type="button" aria-current={current === t.page ? "page" : undefined} onClick={() => onNavigate(t.page)}>
            {t.label}
          </button>
        ))}
      </nav>
      <div className="settings-body">{children}</div>
    </div>
  );
}
