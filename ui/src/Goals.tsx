import { useState, type FormEvent } from "react";
import { ApiError, checkGoal, createGoal, deleteGoal, updateGoal, type CardAnswer, type GoalJSON, type GoalStatus, type GoalStep } from "./api";
import { ReplyCard } from "./ReplyCard";
import { buildSchedule, defaultSchedule, parseSchedule, WEEKDAYS, type Frequency, type ScheduleForm } from "./goalSchedule";
import { goalDeadline, goalHeadline, goalNextCheck, groupCheckins, type Checkin, type GoalDate } from "./goalCheckins";
import { Icon } from "./icons";
import { Markdown } from "./markdown";
import { clockTime } from "./time";
import { Menu, cx, inputClass, type MenuItem } from "./ui";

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

export function GoalForm({ goal, onSaved, onCancel }: { goal?: GoalJSON; onSaved: (id: string) => void; onCancel: () => void }) {
  const [title, setTitle] = useState(goal?.title ?? "");
  const [objective, setObjective] = useState(goal?.objective ?? "");
  const [instructions, setInstructions] = useState(goal?.instructions ?? "");
  const [plan, setPlan] = useState(goal?.plan.map((s) => s.text).join("\n") ?? "");
  const [schedule, setSchedule] = useState<ScheduleForm>(goal ? parseSchedule(goal.schedule) : defaultSchedule);
  const [deadline, setDeadline] = useState(goal?.deadline ?? "");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const set = (patch: Partial<ScheduleForm>) => setSchedule((s) => ({ ...s, ...patch }));

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (saving) return;
    setSaving(true);
    setError("");
    const body = { title, objective, instructions, plan: toPlan(plan, goal?.plan ?? []), schedule: buildSchedule(schedule), deadline };
    try {
      let id = goal?.id ?? "";
      if (goal) {
        // An untouched schedule is left out so a pending check-in is not moved.
        await updateGoal(goal.id, body.schedule === goal.schedule ? { ...body, schedule: undefined } : body);
      } else {
        id = (await createGoal(body)).id;
        // The first check-in starts straight away and drafts a plan if there is none.
        await checkGoal(id).catch(() => {});
      }
      onSaved(id);
    } catch (err) {
      setSaving(false);
      setError(err instanceof ApiError ? err.message : "Could not save the goal.");
    }
  };

  return (
    <form onSubmit={(e) => void submit(e)} className="detail">
      <h2>{goal ? "Edit goal" : "New goal"}</h2>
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
          Deadline
          <input type="date" value={deadline === "none" ? "" : deadline} disabled={deadline === "none"} onChange={(e) => setDeadline(e.target.value)} className={inputClass} />
        </label>
        <label className="flex min-h-10 items-center gap-2 text-sm">
          <input type="checkbox" checked={deadline === "none"} onChange={(e) => setDeadline(e.target.checked ? "none" : "")} />
          No deadline
        </label>
      </div>
      <div className="flex flex-wrap items-end gap-3">
        <label className={field}>
          Check in
          <select value={schedule.frequency} onChange={(e) => set({ frequency: e.target.value as Frequency })} className={inputClass}>
            <option value="daily">Daily</option>
            <option value="weekdays">Weekdays</option>
            <option value="weekly">Weekly</option>
            <option value="manual">No regular check-ins</option>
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
          <button type="button" className="pbtn" onClick={onCancel}>
            Cancel
          </button>
          <button type="submit" className="pbtn primary" disabled={saving}>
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

type ViewProps = {
  goal: GoalJSON;
  /** Sends an answer to the card behind the goal's question. */
  onAnswer: (answer: CardAnswer, change: boolean) => boolean;
  refresh: () => void;
  onEdit: () => void;
  onDeleted: () => void;
};

const waitingLabel = { user: "Waiting for you:", date: "Waiting for a date:", other: "Waiting:" };

const DateCell = ({ label, date }: { label: string; date: GoalDate }) => (
  <div>
    <dt>{label}</dt>
    <dd>
      <b>{date.value}</b>
      {date.note && <span className={cx(date.warn && "detail-warn")}>{date.note}</span>}
    </dd>
  </div>
);

/** One goal in the main window: what it is for, its steps and what each check-in came to. */
export function GoalView({ goal, onAnswer, refresh, onEdit, onDeleted }: ViewProps) {
  const [error, setError] = useState("");
  const running = goal.last_check_status === "running";
  const failed = !running && goal.last_check_status !== "" && goal.last_check_status !== "ok";
  const checkins = groupCheckins(goal.notes);
  const done = goal.plan.filter((s) => s.done).length;
  const headline = goalHeadline(goal);

  const act = (action: Promise<unknown>, after: () => void = refresh) => {
    setError("");
    action.then(after, (err: unknown) => {
      setError(err instanceof ApiError ? err.message : "That did not work.");
      refresh();
    });
  };
  const check = () => act(checkGoal(goal.id));
  const setStatus = (status: GoalStatus) => act(updateGoal(goal.id, { status }));

  const menu: MenuItem[] = [
    { label: "Edit", onPick: onEdit },
    ...(goal.status === "paused" ? [{ label: "Check now", disabled: running, onPick: check }] : []),
    ...(goal.status === "active" ? [{ label: "Pause", onPick: () => setStatus("paused") }] : []),
    ...(goal.status !== "done" ? [{ label: "Mark done", onPick: () => setStatus("done") }] : []),
    { label: "Delete", danger: true, confirm: "Delete this goal?", onPick: () => act(deleteGoal(goal.id), onDeleted) },
  ];

  return (
    <section className="detail" aria-label={goal.title}>
      <header className="detail-head">
        <div>
          <h2>{goal.title}</h2>
          <div className={cx("goal-now", headline.urgent && "urgent")}>{headline.text}</div>
          {failed && <div className="detail-warn">Last check-in: {goal.last_check_status}</div>}
        </div>
        {goal.status === "active" ? (
          <button type="button" className="pbtn" disabled={running} onClick={check}>
            {running ? "Checking in…" : "Check now"}
          </button>
        ) : (
          <button type="button" className="pbtn" onClick={() => setStatus("active")}>
            {goal.status === "done" ? "Reopen" : "Resume"}
          </button>
        )}
        <Menu label={`More for ${goal.title}`} items={menu} />
      </header>
      {error && (
        <div role="alert" className="screen-error">
          {error}
        </div>
      )}
      <dl className="goal-dates">
        <DateCell label="Deadline" date={goalDeadline(goal)} />
        <DateCell label="Next check" date={goalNextCheck(goal)} />
      </dl>
      {!goal.answer && <p className="detail-text">{goal.objective}</p>}
      {goal.card && <ReplyCard key={goal.card.id} card={goal.card} onAnswer={onAnswer} goal />}
      {goal.question && !goal.card && (
        <div className="goal-ask">
          <b>Jammy needs your answer</b>
          <div>{goal.question}</div>
        </div>
      )}
      {goal.answer && (
        <section className="goal-answer">
          <h3>{goal.status === "done" ? "Answer" : "Answer so far"}</h3>
          <b>{goal.answer}</b>
          {goal.answer_detail && <p>{goal.answer_detail}</p>}
          {goal.answered_at && <small>Updated {clockTime(goal.answered_at)}</small>}
        </section>
      )}
      <div className="goal-columns">
        <section>
          <div className="goal-columns-head">
            <h3>Steps</h3>
            {goal.plan.length > 0 && (
              <span>
                {done} of {goal.plan.length}
              </span>
            )}
          </div>
          <GoalProgress plan={goal.plan} />
          {goal.plan.length === 0 && <p className="detail-note">Jammy drafts the steps at its first check-in.</p>}
          <ul className="goal-steps">
            {goal.plan.map((s, i) => (
              <li key={`${i}-${s.text}`} className={cx(s.done && "done")}>
                <span className={cx("goal-mark", !s.done && s.waiting_on)}>
                  {s.done ? <Icon name="check" size={16} /> : s.waiting_on === "user" ? <Icon name="user" size={16} /> : s.waiting_on === "date" ? <Icon name="clock" size={16} /> : <i />}
                </span>
                <span>
                  {s.text}
                  {s.done && <span className="sr-only"> (done)</span>}
                  {s.done && s.proof && <small>{s.proof}</small>}
                  {!s.done && s.blocked && (
                    <small className={cx(s.waiting_on === "user" && "urgent")}>
                      <b>{waitingLabel[s.waiting_on ?? "other"]}</b> {s.blocked}
                    </small>
                  )}
                </span>
              </li>
            ))}
          </ul>
        </section>
        <section>
          <div className="goal-columns-head">
            <h3>Check-ins</h3>
          </div>
          {checkins.length === 0 && <p className="detail-note">{running ? "The first check-in is under way." : "Jammy has not checked in yet."}</p>}
          {checkins.map((c) => (
            <CheckinRow key={c.key} checkin={c} />
          ))}
        </section>
      </div>
    </section>
  );
}

/** A check-in in one line, which opens to Jammy's summary of it and the steps it ticked off. */
function CheckinRow({ checkin }: { checkin: Checkin }) {
  const [open, setOpen] = useState(false);
  const line = (
    <span className="checkin-line">
      <span className="checkin-time">{clockTime(checkin.at)}</span>
      <span>{checkin.headline}</span>
    </span>
  );
  if (!checkin.summary && checkin.steps.length === 0 && checkin.earlier.length === 0) return <div className="checkin plain">{line}</div>;
  return (
    <div className="checkin">
      <button type="button" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
        <Icon name="chevronRight" size={14} className="chev" />
        {line}
      </button>
      {open && (
        <div className="checkin-more">
          {checkin.summary ? <Markdown text={checkin.summary} /> : checkin.earlier.map((note, i) => <p key={i}>{note}</p>)}
          {checkin.steps.length > 0 && (
            <ul aria-label="Steps finished">
              {checkin.steps.map((s) => (
                <li key={s}>
                  <Icon name="check" size={14} />
                  {s}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
    </div>
  );
}
