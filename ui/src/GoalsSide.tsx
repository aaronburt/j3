import type { ReactNode } from "react";
import type { CronJSON, GoalJSON } from "./api";
import { goalStatus } from "./goalCheckins";
import { jobWhen } from "./Jobs";
import { cx } from "./ui";

/** What is open in the main window on Goals. Nothing means the greeting. */
export type GoalPick =
  | { kind: "goal"; id: string; tab: "goal" | "chat" }
  | { kind: "job"; id: string }
  | { kind: "goal-form"; id?: string }
  | { kind: "job-form"; id?: string };

type Props = {
  goals: GoalJSON[];
  crons: CronJSON[];
  tab: "goals" | "jobs";
  setTab: (tab: "goals" | "jobs") => void;
  pick: GoalPick | null;
  setPick: (pick: GoalPick) => void;
};

const order = { active: 0, paused: 1, done: 2 };

/** The goals and scheduled jobs, in the column that holds the chats on Home. */
export function GoalsSide({ goals, crons, tab, setTab, pick, setPick }: Props) {
  const onJobs = tab === "jobs";
  const row = (id: string, title: string, line: ReactNode, urgent: boolean, count: string, active: boolean, open: () => void) => (
    <button key={id} type="button" className={cx("conv", active && "active")} aria-current={active ? "true" : undefined} onClick={open}>
      <span className="conv-label">
        <span className="t">{title}</span>
        <span className={cx("when", urgent && "urgent")}>{line}</span>
      </span>
      {count && <span className="conv-count">{count}</span>}
    </button>
  );
  const isOpen = (kind: "goal" | "job", id: string) => (pick?.kind === kind || pick?.kind === `${kind}-form`) && pick.id === id;

  return (
    <>
      <div className="head">
        <h2>Goals</h2>
        <button type="button" className="pbtn primary" onClick={() => setPick({ kind: onJobs ? "job-form" : "goal-form" })}>
          {onJobs ? "+ New job" : "+ New goal"}
        </button>
      </div>
      <div className="side-tabs" role="group" aria-label="Show">
        <button type="button" aria-pressed={!onJobs} onClick={() => setTab("goals")}>
          Goals
        </button>
        <button type="button" aria-pressed={onJobs} onClick={() => setTab("jobs")}>
          Scheduled
        </button>
      </div>
      <div className="convs">
        {!onJobs && goals.length === 0 && <p className="side-note">No goals yet. A goal is a longer aim that Jammy keeps coming back to. Make one here, or ask for one in any chat.</p>}
        {!onJobs &&
          [...goals]
            .sort((a, b) => order[a.status] - order[b.status] || Number(!a.question) - Number(!b.question))
            .map((g) => {
              const status = goalStatus(g);
              const count = g.plan.length > 0 ? `${g.plan.filter((s) => s.done).length} of ${g.plan.length}` : "";
              return row(g.id, g.title, status.text, status.urgent, count, isOpen("goal", g.id), () => setPick({ kind: "goal", id: g.id, tab: "goal" }));
            })}
        {onJobs && crons.length === 0 && <p className="side-note">No scheduled jobs yet. You can also ask for one in a chat.</p>}
        {onJobs &&
          crons.map((job) => {
            const failed = job.last_status !== "" && job.last_status !== "ok";
            return row(job.id, job.name, failed ? "Last run did not finish" : jobWhen(job), failed, job.enabled ? "" : "Off", isOpen("job", job.id), () => setPick({ kind: "job", id: job.id }));
          })}
      </div>
    </>
  );
}
