import { useState, type FormEvent } from "react";
import { ApiError, createCron, deleteCron, runCron, updateCron, type CronInput, type CronJSON } from "./api";
import { scheduleWords } from "./approvalSummary";
import { userZone } from "./goalSchedule";
import { Icon } from "./icons";
import { relativeTime } from "./time";
import { Menu, Toggle, cx, inputClass } from "./ui";

type Props = {
  crons: CronJSON[];
  refresh: () => void;
  onOpen: (sessionId: string) => void;
};

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

function when(job: CronJSON): string {
  if (job.once) {
    const m = /^(?:CRON_TZ=(\S+) )?(\d{1,2}) (\d{1,2}) (\d{1,2}) (\d{1,2}) \*$/.exec(job.schedule);
    const month = m ? MONTHS[Number(m[5]) - 1] : undefined;
    if (m && month) {
      const zone = m[1] ?? "UTC";
      return `Once, ${m[4]} ${month} at ${m[3].padStart(2, "0")}:${m[2].padStart(2, "0")}${zone === userZone() ? "" : ` ${zone}`}`;
    }
  }
  const words = scheduleWords(job.schedule);
  return words.charAt(0).toUpperCase() + words.slice(1);
}

function input(job: CronJSON): CronInput {
  return {
    name: job.name,
    schedule: job.schedule,
    prompt: job.prompt,
    provider: job.provider,
    model: job.model,
    max_steps: job.max_steps,
    enabled: job.enabled,
  };
}

/** The scheduled jobs, listed beside the goals. */
export function Jobs({ crons, refresh, onOpen }: Props) {
  // The job being edited, "new" for a new one, or nothing.
  const [editing, setEditing] = useState<CronJSON | "new" | null>(null);
  const [error, setError] = useState("");
  const [started, setStarted] = useState("");

  const act = (action: Promise<unknown>, fallback: string, done?: () => void) => {
    setError("");
    setStarted("");
    action.then(
      () => {
        done?.();
        refresh();
      },
      (err: unknown) => setError(err instanceof ApiError ? err.message : fallback),
    );
  };

  return (
    <aside className="jobs" aria-label="Scheduled jobs">
      <h2>Scheduled jobs</h2>
      <p className="jobs-note">These run without you. Times are in {userZone()}.</p>
      {error && (
        <div role="alert" className="screen-error">
          {error}
        </div>
      )}
      {crons.length === 0 && <p className="jobs-note">No scheduled jobs yet. You can also ask for one in a chat.</p>}
      {crons.map((job) => (
        <div key={job.id} className="job-row">
          <div className="job-text" title={job.prompt}>
            <div className="job-name">{job.name}</div>
            <div>{when(job)}</div>
            <div className={cx(job.last_status !== "" && job.last_status !== "ok" && "job-failed")}>
              {started === job.id
                ? "Started"
                : job.last_run_at
                  ? `Last run ${relativeTime(job.last_run_at) || "now"}${job.last_status ? ` · ${job.last_status}` : ""}`
                  : "Never run"}
            </div>
          </div>
          <Toggle on={job.enabled} label={`Enable ${job.name}`} onChange={(enabled) => act(updateCron(job.id, { ...input(job), enabled }), "Could not update job.")} />
          <button
            type="button"
            className="round-btn"
            aria-label={`Run ${job.name} now`}
            title="Run now"
            onClick={() => act(runCron(job.id), "Could not start job.", () => setStarted(job.id))}
          >
            <Icon name="play" />
          </button>
          <Menu
            label={`More for ${job.name}`}
            items={[
              ...(job.last_session_id ? [{ label: "Open last run", onPick: () => onOpen(job.last_session_id) }] : []),
              { label: "Edit", onPick: () => setEditing(job) },
              { label: "Delete", danger: true, confirm: "Delete this job?", onPick: () => act(deleteCron(job.id), "Could not delete job.") },
            ]}
          />
        </div>
      ))}
      {editing ? (
        <JobForm
          key={editing === "new" ? "new" : editing.id}
          job={editing === "new" ? undefined : editing}
          onCancel={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            refresh();
          }}
        />
      ) : (
        <button type="button" className="pbtn jobs-new" onClick={() => setEditing("new")}>
          + New job
        </button>
      )}
    </aside>
  );
}

function JobForm({ job, onSaved, onCancel }: { job?: CronJSON; onSaved: () => void; onCancel: () => void }) {
  const [name, setName] = useState(job?.name ?? "");
  const [schedule, setSchedule] = useState(job?.schedule ?? "");
  const [prompt, setPrompt] = useState(job?.prompt ?? "");
  const [maxSteps, setMaxSteps] = useState(String(job?.max_steps ?? 15));
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (saving) return;
    const steps = Number(maxSteps);
    if (!Number.isInteger(steps) || steps < 1 || steps > 50) {
      setError("Max steps must be a number between 1 and 50.");
      return;
    }
    setError("");
    setSaving(true);
    const body: CronInput = job
      ? { ...input(job), name, schedule, prompt, max_steps: steps }
      : { name, schedule, prompt, provider: "", model: "", max_steps: steps, enabled: true };
    (job ? updateCron(job.id, body) : createCron(body)).then(onSaved, (err: unknown) => {
      setSaving(false);
      setError(err instanceof ApiError ? err.message : "Could not save the job.");
    });
  };

  const field = "flex flex-col gap-1 text-xs font-semibold text-muted";
  return (
    <form onSubmit={submit} className="flat-card job-form">
      <label className={field}>
        Name
        <input value={name} onChange={(e) => setName(e.target.value)} maxLength={80} required placeholder="Morning briefing" className={inputClass} />
      </label>
      <label className={field}>
        Schedule (cron)
        <input value={schedule} onChange={(e) => setSchedule(e.target.value)} required placeholder="0 9 * * *" className={cx(inputClass, "font-mono")} />
      </label>
      <label className={field}>
        What should Jammy do?
        <textarea rows={3} value={prompt} onChange={(e) => setPrompt(e.target.value)} required placeholder="Summarise the news" className={cx(inputClass, "resize-y")} />
      </label>
      <label className={field}>
        Max steps
        <input type="number" min={1} max={50} value={maxSteps} onChange={(e) => setMaxSteps(e.target.value)} className={inputClass} />
      </label>
      {error && <div className="screen-error">{error}</div>}
      <div className="flex justify-end gap-2">
        <button type="button" className="pbtn" disabled={saving} onClick={onCancel}>
          Cancel
        </button>
        <button type="submit" className="pbtn primary" disabled={saving}>
          Save job
        </button>
      </div>
    </form>
  );
}
