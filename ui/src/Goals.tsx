import { useState, type FormEvent, type ReactNode } from "react";
import { ApiError, checkGoal, createGoal, deleteGoal, updateGoal, type GoalJSON, type GoalStep } from "./api";
import { buildSchedule, defaultSchedule, describeSchedule, parseSchedule, WEEKDAYS, type Frequency, type ScheduleForm } from "./goalSchedule";
import { clockTime, relativeTime } from "./time";
import { Card, IconButton, cx, inputClass } from "./ui";

type Props = {
  goals: GoalJSON[];
  refresh: () => void;
  onOpen: (sessionId: string) => void;
};

const button = "h-10 rounded-[10px] border border-line bg-surface px-3 text-sm font-semibold disabled:opacity-40";
const primary = "h-10 rounded-[10px] border border-transparent bg-accent px-3 text-sm font-semibold text-on disabled:opacity-40";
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
    const body = { title, objective, plan: toPlan(plan, goal?.plan ?? []), schedule: buildSchedule(schedule) };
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
            Cron expression (UTC)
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

function Chip({ children, className }: { children: ReactNode; className?: string }) {
  return <span className={cx("rounded-full border border-line px-2.5 py-0.5 text-xs font-semibold", className)}>{children}</span>;
}

function GoalCard({ goal, refresh, onOpen }: { goal: GoalJSON; refresh: () => void; onOpen: (sessionId: string) => void }) {
  const [editing, setEditing] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState("");
  const done = goal.plan.filter((s) => s.done).length;
  const running = goal.last_check_status === "running";
  const latest = goal.notes.at(-1);

  const act = (action: Promise<unknown>) => {
    setError("");
    action.then(refresh, (err: unknown) => {
      setError(err instanceof ApiError ? err.message : "That did not work.");
      refresh();
    });
  };

  const toggle = (i: number) => act(updateGoal(goal.id, { plan: goal.plan.map((s, j) => (j === i ? { ...s, done: !s.done } : s)) }));

  if (editing) {
    return (
      <Card>
        <GoalForm
          goal={goal}
          onCancel={() => setEditing(false)}
          onSaved={() => {
            setEditing(false);
            refresh();
          }}
        />
      </Card>
    );
  }

  return (
    <Card>
      <div className="flex flex-col gap-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <div className="min-w-0 flex-1 text-base font-bold">{goal.title}</div>
          {goal.status !== "active" && <Chip className={goal.status === "done" ? "text-ok" : "text-muted"}>{goal.status}</Chip>}
          {goal.plan.length > 0 && (
            <Chip>
              {done}/{goal.plan.length} steps
            </Chip>
          )}
        </div>
        <div className="text-sm text-muted">{goal.objective}</div>
        {goal.question && (
          <div className="rounded-[12px] border border-line bg-soft px-3 py-2 text-sm">
            <div className="font-semibold text-accent">Jammy needs your answer</div>
            <div>{goal.question}</div>
            <button type="button" className={cx(primary, "mt-2")} onClick={() => onOpen(goal.session_id)}>
              Reply
            </button>
          </div>
        )}
        {goal.plan.length > 0 && (
          <ul className="flex flex-col gap-1">
            {goal.plan.map((s, i) => (
              <li key={`${i}-${s.text}`}>
                <label className="flex items-start gap-2 text-sm">
                  <input type="checkbox" checked={s.done} onChange={() => toggle(i)} className="mt-1" />
                  <span className={cx(s.done && "text-muted line-through")}>{s.text}</span>
                </label>
              </li>
            ))}
          </ul>
        )}
        {latest && (
          <details className="text-sm">
            <summary className="cursor-pointer text-muted">
              <span className="font-semibold">{clockTime(latest.created_at)}</span> {latest.note}
            </summary>
            <ul className="mt-2 flex flex-col gap-1 border-l border-line pl-3">
              {goal.notes
                .slice(0, -1)
                .reverse()
                .map((n) => (
                  <li key={n.id}>
                    <span className="font-semibold text-muted">{clockTime(n.created_at)}</span> {n.note}
                  </li>
                ))}
            </ul>
          </details>
        )}
        <div className="flex flex-wrap gap-x-3 text-xs text-muted">
          <span>{describeSchedule(goal.schedule)}</span>
          {goal.next_check_at && <span>next {clockTime(goal.next_check_at)}</span>}
          {running ? (
            <span className="font-semibold text-accent">checking in now</span>
          ) : (
            goal.last_check_at && (
              <span className={cx(goal.last_check_status !== "ok" && "text-warn")}>
                checked {relativeTime(goal.last_check_at)}
                {goal.last_check_status !== "ok" && `: ${goal.last_check_status}`}
              </span>
            )
          )}
        </div>
        {error && <div className="text-sm font-semibold text-err">{error}</div>}
        <div className="flex flex-wrap items-center gap-2">
          {goal.status !== "done" && (
            <button type="button" className={primary} disabled={running} onClick={() => act(checkGoal(goal.id))}>
              Check in now
            </button>
          )}
          <button type="button" className={button} onClick={() => onOpen(goal.session_id)}>
            Open chat
          </button>
          {goal.status === "active" ? (
            <button type="button" className={button} onClick={() => act(updateGoal(goal.id, { status: "paused" }))}>
              Pause
            </button>
          ) : (
            <button type="button" className={button} onClick={() => act(updateGoal(goal.id, { status: "active" }))}>
              {goal.status === "done" ? "Reopen" : "Resume"}
            </button>
          )}
          {goal.status !== "done" && (
            <button type="button" className={button} onClick={() => act(updateGoal(goal.id, { status: "done" }))}>
              Mark done
            </button>
          )}
          <div className="ml-auto flex gap-1">
            <IconButton icon="edit" label={`Edit ${goal.title}`} onClick={() => setEditing(true)} />
            {confirming ? (
              <button type="button" className={cx(button, "text-err")} autoFocus onBlur={() => setConfirming(false)} onClick={() => act(deleteGoal(goal.id))}>
                Delete?
              </button>
            ) : (
              <IconButton icon="trash" label={`Delete ${goal.title}`} tone="danger" onClick={() => setConfirming(true)} />
            )}
          </div>
        </div>
      </div>
    </Card>
  );
}

export function Goals({ goals, refresh, onOpen }: Props) {
  const [open, setOpen] = useState(false);
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-auto p-3 sm:p-4 md:p-6">
      <div className="flex items-start gap-3">
        <div className="text-muted">
          Longer aims that Jammy keeps coming back to. Each has a plan and its own chat. You can also ask in any chat, for example "save this as a goal and check in weekly".
        </div>
        <IconButton
          icon="plus"
          label={open ? "Close new goal form" : "New goal"}
          tone="primary"
          className="ml-auto shrink-0"
          onClick={() => setOpen((v) => !v)}
        />
      </div>
      {open && (
        <Card>
          <GoalForm
            onCancel={() => setOpen(false)}
            onSaved={() => {
              setOpen(false);
              refresh();
            }}
          />
        </Card>
      )}
      {goals.length === 0 && !open && (
        <Card>
          <div className="px-4 py-6 text-center text-sm text-muted">No saved goals yet.</div>
        </Card>
      )}
      {goals.map((g) => (
        <GoalCard key={g.id} goal={g} refresh={refresh} onOpen={onOpen} />
      ))}
    </div>
  );
}
