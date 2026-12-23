import { useEffect, useState, type FormEvent } from "react";
import { getIntro, type AppJSON, type ApprovalJSON, type GoalJSON, type IntroJSON } from "./api";
import { ApprovalRequest, approvalTitle, type Decide } from "./ApprovalRequest";
import { scheduleWords } from "./approvalSummary";
import { useGreeting } from "./greeting";
import { GoalProgress } from "./Goals";
import { displayTitle } from "./history";
import { Icon, Jar } from "./icons";

const fallbackStarters = [
  { title: "Check my system", prompt: "What's using the most disk space in this workspace?" },
  { title: "Quiet tidy-up", prompt: "Help me pick one small thing to finish tonight, and leave the rest for tomorrow." },
];

type Props = {
  approvals: ApprovalJSON[];
  onDecide: Decide;
  refreshApprovals: () => void;
  goals: GoalJSON[];
  apps: AppJSON[];
  starting: boolean;
  onAsk: (text: string) => void;
  onOpenChat: (sessionId: string) => void;
  onOpenGoals: () => void;
  onOpenApp: (id: string) => void;
  onOpenApps: () => void;
};

/** What needs the person, what Jammy is working on, and a box to ask for more. */
export function Home({ approvals, onDecide, refreshApprovals, goals, apps, starting, onAsk, onOpenChat, onOpenGoals, onOpenApp, onOpenApps }: Props) {
  const [ask, setAsk] = useState("");
  const [intro, setIntro] = useState<IntroJSON | null>(null);
  const greeting = useGreeting();

  useEffect(() => {
    let cancel = false;
    getIntro().then(
      (next) => {
        if (!cancel) setIntro(next);
      },
      () => {},
    );
    return () => {
      cancel = true;
    };
  }, []);

  const title = intro?.enabled && intro.title ? intro.title : greeting.title;
  const starters = intro?.enabled && intro.starters?.length ? intro.starters : fallbackStarters;
  // A goal with a question comes first, however many others there are.
  const current = goals
    .filter((g) => g.status === "active")
    .sort((a, b) => Number(!a.question) - Number(!b.question))
    .slice(0, 3);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const text = ask.trim();
    if (!text || starting) return;
    onAsk(text);
  };

  return (
    <div className="screen screen-home">
      <header className="home-head">
        <div className="home-greeting">
          <Jar />
          <h1>{title}</h1>
        </div>
        <form className="home-ask" onSubmit={submit}>
          <input value={ask} onChange={(e) => setAsk(e.target.value)} aria-label="Ask Jammy anything" placeholder="Ask Jammy anything" autoComplete="off" />
          <button type="submit" aria-label="Send" disabled={!ask.trim() || starting}>
            <Icon name="arrowUp" size={20} />
          </button>
        </form>
      </header>
      <div className="home-body">
        {approvals.map((a) => (
          <NeedsYou onDecide={onDecide} key={a.id} approval={a} onOpenChat={onOpenChat} refresh={refreshApprovals} />
        ))}
        <div className="home-columns">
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
        </div>
        <div className="home-starters">
          {starters.map((s) => (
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
