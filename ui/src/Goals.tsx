import { useState, type FormEvent } from "react";
import { ApiError, checkGoal, createGoal, deleteGoal, updateGoal, type CronJSON, type GoalJSON, type GoalStep } from "./api";
import { buildSchedule, defaultSchedule, describeSchedule, parseSchedule, WEEKDAYS, type Frequency, type ScheduleForm } from "./goalSchedule";
import { Icon } from "./icons";
import { Jobs } from "./Jobs";
import { clockTime, relativeTime } from "./time";
import { Menu, cx, inputClass, type MenuItem } from "./ui";

type Props = {
  goals: GoalJSON[];
  refresh: () => void;
  onOpen: (sessionId: string) => void;
  crons: CronJSON[];
  refreshCrons: () => void;
};

const button = "btn min-h-10 disabled:opacity-40";
const primary = "btn primary min-h-10 disabled:opacity-40";
const field = "flex flex-col gap-1 text-xs font-semibold text-muted";

/** Keeps the done mark of any step whose text is unchanged. */
function toPlan(text: string, old: GoalStep[]): GoalStep[] {
  const done = new Set(old.filter((s) => s.done).map((s) => s.text));
  return text
    .split("\n")
    .map((line) => line.trim())
    .filter(Boolean)
    .map((line) => ({ text: line, done: done.has(line) }));
}

function GoalForm({ goal, onSaved, onCancel }: { goal?: GoalJSON; onSaved: () => void; onCancel: () => void }) {
  const [title, setTitle] = useState(goal?.title ?? "");
  const [objective, setObjective] = useState(goal?.objective ?? "");
  const [instructions, setInstructions] = useState(goal?.instructions ?? "");
  const [plan, setPlan] = useState(goal?.plan.map((s) => s.text).join("\n") ?? "");
  const [schedule, setSchedule] = useState<ScheduleForm>(goal ? parseSchedule(goal.schedule) : defaultSchedule);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const set = (patch: Partial<ScheduleForm>) => setSchedule((s) => ({ ...s, ...patch }));

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (saving) return;
    setSaving(true);
    setError("");
    const body = { title, objective, instructions, plan: toPlan(plan, goal?.plan ?? []), schedule: buildSchedule(schedule) };
    try {
      if (goal) {
        // An untouched schedule is left out so a pending check-in is not moved.
        await updateGoal(goal.id, body.schedule === goal.schedule ? { ...body, schedule: undefined } : body);
      } else {
        const created = await createGoal(body);
        // The first check-in starts straight away and drafts a plan if there is none.
        await checkGoal(created.id).catch(() => {});
      }
      onSaved();
    } catch (err) {
      setSaving(false);
      setError(err instanceof ApiError ? err.message : "Could not save the goal.");
    }
  };

  return (
    <form onSubmit={(e) => void submit(e)} className="flex flex-col gap-3 p-4">
      <label className={field}>
        Name
        <input value={title} onChange={(e) => setTitle(e.target.value)} maxLength={80} required placeholder="Run a 10k" className={inputClass} />
      </label>
      <label className={field}>
        What do you want to achieve?
        <textarea
          rows={3}
          value={objective}
          onChange={(e) => setObjective(e.target.value)}
          maxLength={4000}
          required
          placeholder="Run 10k by June. I can train three times a week."
          className={cx(inputClass, "resize-y")}
        />
      </label>
      {goal && (
        <label className={field}>
          Instructions for check-ins (not shown on the goal)
          <textarea rows={goal.instructions ? 5 : 2} value={instructions} onChange={(e) => setInstructions(e.target.value)} maxLength={4000} className={cx(inputClass, "resize-y")} />
        </label>
      )}
      <label className={field}>
        Plan, one step per line{goal ? "" : " (leave empty and Jammy drafts one)"}
        <textarea rows={goal ? Math.max(3, goal.plan.length) : 2} value={plan} onChange={(e) => setPlan(e.target.value)} className={cx(inputClass, "resize-y")} />
      </label>
      <div className="flex flex-wrap items-end gap-3">
        <label className={field}>
          Check in
          <select value={schedule.frequency} onChange={(e) => set({ frequency: e.target.value as Frequency })} className={inputClass}>
            <option value="daily">Daily</option>
            <option value="weekdays">Weekdays</option>
            <option value="weekly">Weekly</option>
            <option value="manual">Only when I ask</option>
            <option value="custom">Custom (cron)</option>
          </select>
        </label>
        {schedule.frequency === "weekly" && (
          <label className={field}>
            On
            <select value={schedule.day} onChange={(e) => set({ day: Number(e.target.value) })} className={inputClass}>
              {WEEKDAYS.map((d, i) => (
                <option key={d} value={i}>
                  {d}
                </option>
              ))}
            </select>
          </label>
        )}
        {(schedule.frequency === "daily" || schedule.frequency === "weekdays" || schedule.frequency === "weekly") && (
          <label className={field}>
            At
            <input type="time" required value={schedule.time} onChange={(e) => set({ time: e.target.value })} className={inputClass} />
          </label>
        )}
        {schedule.frequency === "custom" && (
          <label className={cx(field, "min-w-48 flex-1")}>
            Cron expression (your time zone)
            <input value={schedule.custom} required onChange={(e) => set({ custom: e.target.value })} placeholder="0 9 1 * *" className={cx(inputClass, "font-mono")} />
          </label>
        )}
        <div className="ml-auto flex gap-2">
          <button type="button" className={button} onClick={onCancel}>
            Cancel
          </button>
          <button type="submit" className={primary} disabled={saving}>
            {goal ? "Save" : "Save and start"}
          </button>
        </div>
      </div>
      {error && <div className="text-sm font-semibold text-err">{error}</div>}
    </form>
  );
}

/** How far a goal's plan has got, one bar to a step. */
export function GoalProgress({ plan }: { plan: GoalStep[] }) {
  if (plan.length === 0) return null;
  const done = plan.filter((s) => s.done).length;
  return (
    <span className={cx("progress", plan.length > 12 && "tight")} aria-hidden="true">
      {plan.map((s, i) => (
        <i key={`${i}-${s.text}`} className={cx(i < done && "done")} />
      ))}
    </span>
  );
}

function subtitle(goal: GoalJSON): string {
  if (goal.status === "paused") return "Paused";
  if (goal.status === "done") return "Done";
  return goal.schedule ? `Checks in: ${describeSchedule(goal.schedule)}` : "Checks in only when you ask";
}

function resumes(at: string): string {
  return Date.parse(at) > Date.now() ? `Looks again ${clockTime(at)}` : "Carries on at the next heartbeat";
}

function GoalCard({ goal, refresh, onOpen }: { goal: GoalJSON; refresh: () => void; onOpen: (sessionId: string) => void }) {
  const [editing, setEditing] = useState(false);
  const [history, setHistory] = useState(false);
  const [error, setError] = useState("");
  const running = goal.last_check_status === "running";
  const failed = !running && goal.last_check_status !== "" && goal.last_check_status !== "ok";
  const latest = goal.notes.at(-1);

  const act = (action: Promise<unknown>) => {
    setError("");
    action.then(refresh, (err: unknown) => {
      setError(err instanceof ApiError ? err.message : "That did not work.");
      refresh();
    });
  };

  const toggle = (i: number) => act(updateGoal(goal.id, { plan: goal.plan.map((s, j) => (j === i ? { ...s, done: !s.done } : s)) }));
  const check = () => act(checkGoal(goal.id));

  if (editing) {
    return (
      <section className="flat-card">
        <GoalForm
          goal={goal}
          onCancel={() => setEditing(false)}
          onSaved={() => {
            setEditing(false);
            refresh();
          }}
        />
      </section>
    );
  }

  const menu: MenuItem[] = [
    ...(goal.question ? [{ label: "Open chat", onPick: () => onOpen(goal.session_id) }] : []),
    ...(goal.status === "paused" ? [{ label: "Check now", disabled: running, onPick: check }] : []),
    ...(goal.status === "active" ? [{ label: "Pause", onPick: () => act(updateGoal(goal.id, { status: "paused" })) }] : []),
    { label: "Edit", onPick: () => setEditing(true) },
    ...(goal.status !== "done" ? [{ label: "Mark done", onPick: () => act(updateGoal(goal.id, { status: "done" })) }] : []),
    { label: "Delete", danger: true, confirm: "Delete this goal?", onPick: () => act(deleteGoal(goal.id)) },
  ];

  return (
    <section className="flat-card goal-card">
      <div className="goal-head">
        <div>
          <h2>{goal.title}</h2>
          <div className="goal-when">
            {subtitle(goal)}
            {running && <b> · checking in now</b>}
          </div>
          {failed && <div className="goal-warn">Last check-in: {goal.last_check_status}</div>}
        </div>
        <Menu label={`More for ${goal.title}`} items={menu} />
      </div>
      {/* The middle of the card scrolls, so long text never makes it taller. */}
      <div className="goal-body">
        <p className="goal-objective">{goal.objective}</p>
        <GoalProgress plan={goal.plan} />
        {goal.plan.length > 0 && (
          <ul className="goal-steps">
            {goal.plan.map((s, i) => (
              <li key={`${i}-${s.text}`}>
                <button type="button" role="checkbox" aria-checked={s.done} className={cx(s.done && "done")} onClick={() => toggle(i)}>
                  <span className="goal-mark">{s.done ? <Icon name="check" size={16} /> : <i />}</span>
                  <span className="goal-step-text" title={s.text}>
                    {s.text}
                  </span>
                </button>
              </li>
            ))}
          </ul>
        )}
      </div>
      {goal.question && (
        <div className="goal-question">
          <b>Jammy needs your answer</b>
          <div>{goal.question}</div>
        </div>
      )}
      {latest && (
        <div className="goal-checkin">
          <button type="button" aria-expanded={history} onClick={() => setHistory((v) => !v)}>
            <Icon name="chevronRight" size={12} className="chev" />
            Last check-in, {clockTime(goal.last_check_at ?? latest.created_at)}
          </button>
          {history && (
            <ul>
              {[...goal.notes].reverse().map((n) => (
                <li key={n.id}>
                  <b>{clockTime(n.created_at)}</b> {n.note}
                </li>
              ))}
              {goal.resume_at && <li>{resumes(goal.resume_at)}</li>}
              {goal.next_check_at && <li>Next check-in {clockTime(goal.next_check_at)}</li>}
              {goal.last_check_at && <li>Checked {relativeTime(goal.last_check_at)}</li>}
            </ul>
          )}
        </div>
      )}
      {error && <div className="screen-error">{error}</div>}
      <div className="goal-actions">
        {goal.question ? (
          <button type="button" className="pbtn primary" onClick={() => onOpen(goal.session_id)}>
            Reply
          </button>
        ) : (
          <button type="button" className="pbtn text" onClick={() => onOpen(goal.session_id)}>
            Open chat
          </button>
        )}
        {goal.status === "active" ? (
          <button type="button" className="pbtn text" disabled={running} onClick={check}>
            Check now
          </button>
        ) : (
          <button type="button" className="pbtn text" onClick={() => act(updateGoal(goal.id, { status: "active" }))}>
            {goal.status === "done" ? "Reopen" : "Resume"}
          </button>
        )}
      </div>
    </section>
  );
}

const order = { active: 0, paused: 1, done: 2 };

export function Goals({ goals, refresh, onOpen, crons, refreshCrons }: Props) {
  const [open, setOpen] = useState(false);
  return (
    <div className="screen screen-goals">
      <header className="screen-head">
        <h1>Goals</h1>
        <button type="button" className="pbtn primary" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
          {open ? "Close" : "+ New goal"}
        </button>
      </header>
      <div className="goals-layout">
        <div className="goals-grid">
          {open && (
            <section className="flat-card goal-new">
              <GoalForm
                onCancel={() => setOpen(false)}
                onSaved={() => {
                  setOpen(false);
                  refresh();
                }}
              />
            </section>
          )}
          {goals.length === 0 && !open && (
            <p className="goals-empty">
              No goals yet. A goal is a longer aim that Jammy keeps coming back to. Make one here, or ask in any chat, for example "save this as a goal and check in weekly".
            </p>
          )}
          {[...goals]
            .sort((a, b) => order[a.status] - order[b.status])
            .map((g) => (
              <GoalCard key={g.id} goal={g} refresh={refresh} onOpen={onOpen} />
            ))}
        </div>
        <Jobs crons={crons} refresh={refreshCrons} onOpen={onOpen} />
      </div>
    </div>
  );
}
