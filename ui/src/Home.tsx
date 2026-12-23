import { useState, type FormEvent, type KeyboardEvent } from "react";
import type { AppJSON, ApprovalJSON, GoalJSON } from "./api";
import { ApprovalRequest, approvalTitle, type Decide } from "./ApprovalRequest";
import { scheduleWords } from "./approvalSummary";
import { GoalProgress } from "./Goals";
import { Hello } from "./Hello";
import { displayTitle } from "./history";
import { Icon, Jar } from "./icons";
import { useIntro } from "./intro";

type ListsProps = {
  goals: GoalJSON[];
  apps: AppJSON[];
  onOpenGoals: () => void;
  onOpenApp: (id: string) => void;
  onOpenApps: () => void;
};

/** Goals in progress and pinned apps: beside Home on a wide screen, under the ask box on a phone. */
export function HomeLists({ goals, apps, onOpenGoals, onOpenApp, onOpenApps }: ListsProps) {
  // A goal with a question comes first, however many others there are.
  const current = goals
    .filter((g) => g.status === "active")
    .sort((a, b) => Number(!a.question) - Number(!b.question))
    .slice(0, 3);

  return (
    <>
      {current.length > 0 && (
        <section className="home-goals">
          <div className="section-head">
            <h2>Goals in progress</h2>
            <button type="button" className="pbtn text" onClick={onOpenGoals}>
              All goals
            </button>
          </div>
          {current.map((g) => (
            <button key={g.id} type="button" className="flat-card goal-summary" onClick={onOpenGoals}>
              <span className="goal-summary-head">
                <b>{g.title}</b>
                {g.plan.length > 0 && (
                  <span>
                    {g.plan.filter((s) => s.done).length} of {g.plan.length}
                  </span>
                )}
              </span>
              <GoalProgress plan={g.plan} />
              {g.question && <span className="goal-summary-ask">Asks: {g.question}</span>}
            </button>
          ))}
        </section>
      )}
      <section className="home-apps">
        <div className="section-head">
          <h2>Pinned apps</h2>
          <button type="button" className="pbtn text" onClick={onOpenApps}>
            All apps
          </button>
        </div>
        {apps.length === 0 && <p className="home-note">Ask Jammy for a tracker or planner and it can live here.</p>}
        {apps.map((app) => (
          <button key={app.id} type="button" className="flat-card app-tile" onClick={() => onOpenApp(app.id)}>
            <span className="app-letter" aria-hidden="true">
              {app.name.slice(0, 1).toUpperCase()}
            </span>
            <span className="app-tile-text">
              <b>{app.name}</b>
              {app.schedule && <span>{app.paused ? "Refresh paused" : scheduleWords(app.schedule)}</span>}
            </span>
          </button>
        ))}
      </section>
    </>
  );
}

type Props = ListsProps & {
  /** A wide screen shows the lists beside Home, and Home itself is laid out like an empty chat. */
  wide: boolean;
  approvals: ApprovalJSON[];
  onDecide: Decide;
  refreshApprovals: () => void;
  starting: boolean;
  onAsk: (text: string) => void;
  onOpenChat: (sessionId: string) => void;
};

/** What needs the person, what Jammy is working on, and a box to ask for more. */
export function Home({ wide, approvals, onDecide, refreshApprovals, starting, onAsk, onOpenChat, ...lists }: Props) {
  const [ask, setAsk] = useState("");
  const intro = useIntro(true);

  const submit = (e?: FormEvent) => {
    e?.preventDefault();
    const text = ask.trim();
    if (!text || starting) return;
    onAsk(text);
  };

  const needsYou = approvals.map((a) => (
    <NeedsYou onDecide={onDecide} key={a.id} approval={a} onOpenChat={onOpenChat} refresh={refreshApprovals} />
  ));

  if (wide) {
    const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
      if (e.key !== "Enter" || e.shiftKey || e.metaKey || e.ctrlKey || e.nativeEvent.isComposing) return;
      e.preventDefault();
      submit();
    };
    return (
      <>
        <div className="scroll">
          <div className="column is-empty">
            <section className="hello">
              <Hello
                intro={intro}
                level="h1"
                onStarter={(prompt) => {
                  setAsk(prompt);
                  document.getElementById("homeMsg")?.focus();
                }}
              />
            </section>
            {needsYou}
          </div>
        </div>
        <div className="composer-shell">
          <form className="composer home-composer" onSubmit={submit}>
            <div className="inner">
              <div>
                <textarea
                  id="homeMsg"
                  rows={1}
                  value={ask}
                  onChange={(e) => setAsk(e.target.value)}
                  onKeyDown={onKeyDown}
                  aria-label="Ask Jammy anything"
                  placeholder="Ask Jammy anything"
                />
              </div>
              <div className="bar">
                <button type="submit" className="send" aria-label="Send" title="Send" disabled={!ask.trim() || starting}>
                  <Icon name="arrowUp" size={20} />
                </button>
              </div>
            </div>
          </form>
        </div>
      </>
    );
  }

  return (
    <div className="screen screen-home">
      <header className="home-head">
        <div className="home-greeting">
          <Jar />
          <h1>{intro.title}</h1>
        </div>
        <form className="home-ask" onSubmit={submit}>
          <input value={ask} onChange={(e) => setAsk(e.target.value)} aria-label="Ask Jammy anything" placeholder="Ask Jammy anything" autoComplete="off" />
          <button type="submit" aria-label="Send" disabled={!ask.trim() || starting}>
            <Icon name="arrowUp" size={20} />
          </button>
        </form>
      </header>
      <div className="home-body">
        {needsYou}
        <div className="home-columns">
          <HomeLists {...lists} />
        </div>
        <div className="home-starters">
          {intro.starters.map((s) => (
            <button key={s.title} type="button" className="pbtn" onClick={() => setAsk(s.prompt)}>
              {s.title}
            </button>
          ))}
        </div>
      </div>
    </div>
  );
}

type NeedsYouProps = {
  approval: ApprovalJSON;
  onDecide: Decide;
  onOpenChat: (id: string) => void;
  refresh: () => void;
};

function NeedsYou({ approval, onDecide, onOpenChat, refresh }: NeedsYouProps) {
  const [review, setReview] = useState(false);
  return (
    <section className="needs-you">
      <div className="needs-you-line">
        <div>
          <div className="needs-you-chat">{displayTitle(approval)}</div>
          <div className="needs-you-ask">{approvalTitle(approval)}</div>
        </div>
        <button type="button" aria-expanded={review} onClick={() => setReview((v) => !v)}>
          Review
        </button>
      </div>
      {review && (
        <div className="needs-you-detail">
          <ApprovalRequest approval={approval} onDecide={onDecide} onOpenChat={onOpenChat} refresh={refresh} />
        </div>
      )}
    </section>
  );
}
