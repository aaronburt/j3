import { useState, type FormEvent } from "react";
import { ApiError, createCron, deleteCron, replyApproval, runCron, updateCron, type ApprovalJSON, type CronJSON } from "./api";
import { userZone } from "./goalSchedule";
import { relativeTime } from "./time";
import { Card, IconButton, Row, Toggle, cx, inputClass } from "./ui";

type Props = {
  crons: CronJSON[];
  refresh: () => void;
  onOpen: (sessionId: string) => void;
  approvals: ApprovalJSON[];
  refreshApprovals: () => void;
};

export function Crons({ crons, refresh, onOpen, approvals, refreshApprovals }: Props) {
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [schedule, setSchedule] = useState("");
  const [prompt, setPrompt] = useState("");
  const [maxSteps, setMaxSteps] = useState("15");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");

  const fail = (err: unknown, fallback: string) => setError(err instanceof ApiError ? err.message : fallback);

  const toggle = (c: CronJSON, enabled: boolean) => {
    setError("");
    updateCron(c.id, {
      name: c.name,
      schedule: c.schedule,
      prompt: c.prompt,
      provider: c.provider,
      model: c.model,
      max_steps: c.max_steps,
      enabled,
    }).then(refresh, (err: unknown) => fail(err, "Could not update job."));
  };

  const remove = (c: CronJSON) => {
    setError("");
    deleteCron(c.id).then(refresh, (err: unknown) => fail(err, "Could not delete job."));
  };

  const run = (c: CronJSON) => {
    setError("");
    runCron(c.id).then(() => {}, (err: unknown) => fail(err, "Could not start job."));
  };

  const decide = (a: ApprovalJSON, approve: boolean) => {
    setError("");
    replyApproval(a.id, approve)
      .catch((err: unknown) => fail(err, "Could not answer the request."))
      .finally(refreshApprovals);
  };

  const closeForm = () => {
    setOpen(false);
    setError("");
  };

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
    createCron({ name, schedule, prompt, provider: "", model: "", max_steps: steps, enabled: true }).then(
      () => {
        setSaving(false);
        setOpen(false);
        setName("");
        setSchedule("");
        setPrompt("");
        setMaxSteps("15");
        refresh();
      },
      (err: unknown) => {
        setSaving(false);
        fail(err, "Could not create job.");
      },
    );
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-auto p-3 sm:p-4 md:p-6">
      <div className="flex items-start gap-3">
        <div className="text-muted">Jobs run without you. One that needs approval waits here for up to 24 hours, and so does a chat you've closed. You can also ask in any chat, for example "check this every morning". Times are in {userZone()}.</div>
        <IconButton
          icon="plus"
          label={open ? "Close new job form" : "New job"}
          tone="primary"
          className="ml-auto shrink-0"
          onClick={() => {
            if (open) closeForm();
            else setOpen(true);
          }}
        />
      </div>
      {error && <div className="text-sm font-semibold text-err">{error}</div>}
      {approvals.length > 0 && (
        <Card>
          <div className="px-4 py-3.5 font-bold">Waiting for your approval</div>
          {approvals.map((a) => (
            <Row key={a.id} className="flex-wrap gap-y-2">
              <div className="min-w-0 flex-1 basis-full">
                <div className="font-semibold">
                  {a.title} wants to use <code className="font-mono">{a.tool}</code>
                </div>
                {a.reason && <div className="text-xs text-warn">{a.reason}</div>}
                <pre className="mt-1 max-h-48 overflow-auto whitespace-pre-wrap break-all rounded-[10px] border border-line bg-bg p-2 font-mono text-xs">{a.preview}</pre>
              </div>
              <div className="ml-auto flex items-center gap-2">
                <button type="button" className="h-10 rounded-[10px] border border-line bg-surface px-3 font-semibold text-muted" onClick={() => onOpen(a.session_id)}>
                  Open
                </button>
                <button type="button" className="h-10 rounded-[10px] border border-line bg-surface px-3 font-semibold text-err" onClick={() => decide(a, false)}>
                  Deny
                </button>
                <button type="button" className="h-10 rounded-[10px] border border-transparent bg-accent px-3 font-semibold text-on" onClick={() => decide(a, true)}>
                  Approve
                </button>
              </div>
            </Row>
          ))}
        </Card>
      )}
      {open && (
        <Card>
          <form onSubmit={submit} className="flex flex-col gap-3 p-4">
            <div className="grid gap-3 md:grid-cols-2">
              <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
                Name
                <input
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  maxLength={80}
                  required
                  placeholder="Morning briefing"
                  className={inputClass}
                />
              </label>
              <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
                Schedule
                <input
                  value={schedule}
                  onChange={(e) => setSchedule(e.target.value)}
                  required
                  placeholder="0 9 * * *"
                  className={cx(inputClass, "font-mono")}
                />
              </label>
            </div>
            <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
              Prompt
              <textarea
                rows={3}
                value={prompt}
                onChange={(e) => setPrompt(e.target.value)}
                required
                placeholder="Summarise yesterday's emails"
                className={cx(inputClass, "resize-y")}
              />
            </label>
            <div className="flex flex-wrap items-end gap-3">
              <label className="flex w-32 flex-col gap-1 text-xs font-semibold text-muted">
                Max steps
                <input
                  type="number"
                  min={1}
                  max={50}
                  value={maxSteps}
                  onChange={(e) => setMaxSteps(e.target.value)}
                  className={inputClass}
                />
              </label>
              <div className="ml-auto flex gap-2">
                <IconButton
                  type="submit"
                  icon="save"
                  label="Save job"
                  tone="primary"
                  disabled={saving}
                  className={cx(saving && "opacity-40")}
                />
                <IconButton icon="x" label="Cancel new job" disabled={saving} className={cx(saving && "opacity-40")} onClick={closeForm} />
              </div>
            </div>
          </form>
        </Card>
      )}
      <Card>
        {crons.length === 0 && <div className="px-4 py-6 text-center text-sm text-muted">No scheduled jobs yet.</div>}
        {crons.map((c, i) => {
          const last = c.last_run_at ? relativeTime(c.last_run_at) || "now" : "never";
          return (
            <Row key={c.id} className={cx("flex-wrap gap-y-2", i === 0 && "border-t-0")}>
              <Toggle on={c.enabled} label={`Enable ${c.name}`} onChange={(v) => toggle(c, v)} />
              <div className="min-w-0 flex-1 basis-[calc(100%-52px)] sm:basis-auto">
                <div className="truncate font-semibold">{c.name}</div>
                <div className="truncate text-xs text-muted">{c.prompt}</div>
              </div>
              <div className="flex basis-full flex-wrap items-center gap-2 pl-[52px] sm:basis-auto sm:pl-0">
                <span className="rounded-full bg-line px-2.5 py-0.5 font-mono text-xs font-semibold">{c.schedule}</span>
                <span className="text-xs text-muted">last run {last}</span>
                <span
                  className={cx(
                    "rounded-full border border-line px-2.5 py-0.5 text-xs font-semibold",
                    c.last_status === "ok" ? "text-ok" : c.last_status === "" ? "text-muted" : "text-warn",
                  )}
                >
                  {c.last_status || "never run"}
                </span>
                <div className="ml-auto flex items-center gap-0.5 sm:ml-0">
                  <IconButton icon="auto" label={`Run ${c.name} now`} onClick={() => run(c)} />
                  <IconButton
                    icon="open"
                    label={`Open ${c.name} session`}
                    disabled={!c.last_session_id}
                    className={cx(!c.last_session_id && "opacity-40")}
                    onClick={() => {
                      if (c.last_session_id) onOpen(c.last_session_id);
                    }}
                  />
                  <IconButton icon="trash" label={`Delete ${c.name}`} tone="danger" onClick={() => remove(c)} />
                </div>
              </div>
            </Row>
          );
        })}
      </Card>
    </div>
  );
}
