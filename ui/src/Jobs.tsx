import { useState, type FormEvent } from "react";
import { ApiError, createCron, deleteCron, runCron, updateCron, type CronInput, type CronJSON } from "./api";
import { scheduleWords } from "./approvalSummary";
import { userZone } from "./goalSchedule";
import { relativeTime } from "./time";
import { Menu, cx, inputClass } from "./ui";

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

/** When a job runs, in words. */
export function jobWhen(job: CronJSON): string {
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

function lastRun(job: CronJSON): string {
  if (!job.last_run_at) return "Never run";
  return `${relativeTime(job.last_run_at) || "now"}${job.last_status ? ` · ${job.last_status}` : ""}`;
}

type ViewProps = {
  job: CronJSON;
  refresh: () => void;
  onOpen: (sessionId: string) => void;
  onEdit: () => void;
  onDeleted: () => void;
};

/** One scheduled job in the main window. */
export function JobView({ job, refresh, onOpen, onEdit, onDeleted }: ViewProps) {
  const [error, setError] = useState("");
  const [started, setStarted] = useState(false);

  const act = (action: Promise<unknown>, fallback: string, after: () => void = refresh) => {
    setError("");
    setStarted(false);
    action.then(after, (err: unknown) => setError(err instanceof ApiError ? err.message : fallback));
  };
  const failed = job.last_status !== "" && job.last_status !== "ok";

  return (
    <section className="detail" aria-label={job.name}>
      <header className="detail-head">
        <div>
          <h2>{job.name}</h2>
          <div className="detail-when">
            {jobWhen(job)}
            {!job.enabled && " · off"}
          </div>
        </div>
        <button
          type="button"
          className="pbtn"
          disabled={started}
          onClick={() =>
            act(runCron(job.id), "Could not start job.", () => {
              setStarted(true);
              refresh();
            })
          }
        >
          {started ? "Started" : "Run now"}
        </button>
        <Menu
          label={`More for ${job.name}`}
          items={[
            { label: "Edit", onPick: onEdit },
            { label: job.enabled ? "Turn off" : "Turn on", onPick: () => act(updateCron(job.id, { ...input(job), enabled: !job.enabled }), "Could not update job.") },
            { label: "Delete", danger: true, confirm: "Delete this job?", onPick: () => act(deleteCron(job.id), "Could not delete job.", onDeleted) },
          ]}
        />
      </header>
      {error && (
        <div role="alert" className="screen-error">
          {error}
        </div>
      )}
      <div>
        <h3>What Jammy does</h3>
        <p className="detail-text">{job.prompt}</p>
      </div>
      <div>
        <h3>Last run</h3>
        <p className={cx("detail-text", failed && "detail-warn")}>{lastRun(job)}</p>
        {job.last_session_id && (
          <button type="button" className="pbtn detail-link" onClick={() => onOpen(job.last_session_id)}>
            Open last run
          </button>
        )}
      </div>
    </section>
  );
}

export function JobForm({ job, onSaved, onCancel }: { job?: CronJSON; onSaved: (id: string) => void; onCancel: () => void }) {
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
    (job ? updateCron(job.id, body) : createCron(body)).then((saved) => onSaved(job?.id ?? saved.id), (err: unknown) => {
      setSaving(false);
      setError(err instanceof ApiError ? err.message : "Could not save the job.");
    });
  };

  const field = "flex flex-col gap-1 text-xs font-semibold text-muted";
  return (
    <form onSubmit={submit} className="detail">
      <h2>{job ? "Edit job" : "New job"}</h2>
      <label className={field}>
        Name
        <input value={name} onChange={(e) => setName(e.target.value)} maxLength={80} required placeholder="Morning briefing" className={inputClass} />
      </label>
      <label className={field}>
        Schedule (cron, in {userZone()})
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
