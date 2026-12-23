import type { AppJSON, Suggestion } from "./api";
import { AppBody } from "./AppFrame";
import { Icon } from "./icons";
import type { LiveIntro } from "./intro";

export type SuggestionActions = {
  apps: AppJSON[];
  onIdea: (prompt: string) => void;
  onOpenChat: (sessionId: string) => void;
  onOpenApp: (id: string) => void;
};

const kinds = {
  chat: { label: "Pick up where you left off", icon: "chat" },
  idea: { label: "New idea", icon: "sparkle" },
  app: { label: "Your app", icon: "apps" },
} as const;

/** The cards under the greeting. A simple app is used right on its card. */
export function Suggestions({ intro, apps, onIdea, onOpenChat, onOpenApp }: { intro: LiveIntro } & SuggestionActions) {
  const pick = (s: Suggestion) => {
    if (s.kind === "idea") onIdea(s.prompt);
    else if (s.kind === "chat") onOpenChat(s.session_id);
    else onOpenApp(s.app_id);
  };
  return (
    <div className="suggest">
      <div className={intro.thinking ? "suggest-cards thinking" : "suggest-cards"}>
        {intro.suggestions.map((s) => {
          const app = s.kind === "app" ? apps.find((a) => a.id === s.app_id) : undefined;
          return (
            <div key={`${s.kind}-${s.title}`} className="suggest-card">
              <button type="button" className="suggest-pick" title={s.kind === "idea" ? s.prompt : undefined} onClick={() => pick(s)}>
                <span className="suggest-kind">
                  <Icon name={kinds[s.kind].icon} size={14} />
                  {kinds[s.kind].label}
                </span>
                <b>{s.title}</b>
                {!app?.card && s.why && <span className="suggest-why">{s.why}</span>}
              </button>
              {app?.card && <AppBody app={app} onOpen={() => pick(s)} />}
            </div>
          );
        })}
      </div>
      {intro.more && (
        <button type="button" className="pbtn text" onClick={intro.more} disabled={intro.thinking}>
          {intro.thinking ? "Thinking…" : "Suggest something else"}
        </button>
      )}
      {intro.moreError && (
        <div role="alert" className="suggest-error">
          {intro.moreError}
        </div>
      )}
    </div>
  );
}
