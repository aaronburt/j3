import { useEffect, useRef, useState, type FormEvent } from "react";
import { ApiError, appPageURL, deleteApp, runCron, saveAppState, setAppSchedule, type AppJSON } from "./api";
import { localSchedule, userZone } from "./goalSchedule";
import { appBridgeValue, createSaver } from "./appBridge";
import { relativeTime } from "./time";
import { Card, IconButton, cx, inputClass } from "./ui";

const presets = [
  { label: "Every hour", value: "0 * * * *" },
  { label: "Every morning (07:00)", value: "0 7 * * *" },
  { label: "Every Monday (07:00)", value: "0 7 * * 1" },
];

function subtitle(app: AppJSON): string {
  const parts = [`updated ${relativeTime(app.updated_at) || "now"}`];
  if (app.schedule) parts.push(app.paused ? "refresh paused" : `refreshes ${scheduleLabel(app.schedule)}`);
  if (app.schedule && app.last_status && app.last_status !== "ok") parts.push(`last refresh: ${app.last_status}`);
  return parts.join(" · ");
}

function scheduleLabel(saved: string): string {
  const schedule = localSchedule(saved);
  return presets.find((p) => p.value === schedule)?.label.toLowerCase() ?? `on ${schedule}`;
}

type Props = {
  apps: AppJSON[];
  activeId: string;
  onOpen: (id: string) => void;
  refresh: () => void;
};

export function Apps({ apps, activeId, onOpen, refresh }: Props) {
  const active = apps.find((a) => a.id === activeId);
  if (active) return <AppView key={active.id} app={active} onBack={() => onOpen("")} refresh={refresh} />;
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-auto p-3 sm:p-4 md:p-6">
      <div className="text-muted">
        Trackers, planners and dashboards pinned from chat. Ask Jammy to make one and keep it updated, or use Pin on an HTML attachment.
      </div>
      {apps.length === 0 ? (
        <Card>
          <div className="px-4 py-6 text-center text-sm text-muted">No pinned apps yet.</div>
        </Card>
      ) : (
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {apps.map((a) => (
            <button key={a.id} type="button" onClick={() => onOpen(a.id)} className="glass-card flex flex-col gap-1 p-4 text-start">
              <span className="truncate font-semibold">{a.name}</span>
              <span className="text-xs text-muted">{subtitle(a)}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

function AppView({ app, onBack, refresh }: { app: AppJSON; onBack: () => void; refresh: () => void }) {
  const frame = useRef<HTMLIFrameElement>(null);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [scheduling, setScheduling] = useState(false);
  const [confirming, setConfirming] = useState(false);

  const fail = (err: unknown, fallback: string) => setError(err instanceof ApiError ? err.message : fallback);

  useEffect(() => {
    const save = createSaver(
      (state) => saveAppState(app.id, state),
      (err) => setError(err instanceof ApiError ? err.message : "Could not save what you changed."),
    );
    const onMessage = (e: MessageEvent) => {
      // The frame has an opaque origin, so identify it by its window.
      if (!frame.current || e.source !== frame.current.contentWindow) return;
      const value = appBridgeValue(e.data);
      if (value === null) return;
      if (value.error) setError(value.error);
      else save(value.state);
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [app.id]);

  const runNow = () => {
    setError("");
    runCron(app.cron_id).then(
      () => setNotice("Refresh started. The page reloads if anything changed."),
      (err: unknown) => fail(err, "Could not start the refresh."),
    );
  };

  const unpin = () => {
    setError("");
    deleteApp(app.id).then(
      () => {
        onBack();
        refresh();
      },
      (err: unknown) => fail(err, "Could not unpin."),
    );
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2 p-2 sm:p-3">
      <div className="flex flex-wrap items-center gap-2">
        <IconButton icon="chevronRight" label="All apps" className="rotate-180" onClick={onBack} />
        <div className="min-w-0 flex-1">
          <div className="truncate font-semibold">{app.name}</div>
          <div className="truncate text-xs text-muted">{subtitle(app)}</div>
        </div>
        {app.schedule && <IconButton icon="auto" label="Refresh now" onClick={runNow} />}
        <IconButton icon="clock" label="Keep updated" aria-pressed={scheduling} onClick={() => setScheduling((v) => !v)} />
        {confirming ? (
          <button
            type="button"
            autoFocus
            onBlur={() => setConfirming(false)}
            onClick={unpin}
            className="h-10 rounded-[10px] border border-line bg-surface px-3 text-sm font-semibold text-err"
          >
            Delete app and its data?
          </button>
        ) : (
          <IconButton icon="trash" label="Unpin" tone="danger" onClick={() => setConfirming(true)} />
        )}
      </div>
      {error && (
        <div role="alert" className="text-sm font-semibold text-err">
          {error}
        </div>
      )}
      {notice && <div className="text-xs text-muted">{notice}</div>}
      {scheduling && (
        <ScheduleForm
          app={app}
          onDone={() => {
            setScheduling(false);
            setNotice("");
            refresh();
          }}
        />
      )}
      <iframe
        ref={frame}
        key={app.rev}
        src={appPageURL(app.id, app.rev)}
        title={app.name}
        sandbox="allow-scripts"
        referrerPolicy="no-referrer"
        className="min-h-0 w-full flex-1 rounded-lg border border-line bg-white"
      />
    </div>
  );
}

function ScheduleForm({ app, onDone }: { app: AppJSON; onDone: () => void }) {
  const [schedule, setSchedule] = useState(localSchedule(app.schedule) || presets[1].value);
  const [instructions, setInstructions] = useState(app.instructions);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);

  const send = (next: string) => {
    setSaving(true);
    setError("");
    setAppSchedule(app.id, next, instructions).then(onDone, (err: unknown) => {
      setSaving(false);
      setError(err instanceof ApiError ? err.message : "Could not save the schedule.");
    });
  };

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!saving) send(schedule.trim());
  };

  const custom = !presets.some((p) => p.value === schedule);

  return (
    <Card>
      <form onSubmit={submit} className="flex flex-col gap-3 p-4">
        <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
          What should Jammy keep updated?
          <textarea
            rows={2}
            required
            value={instructions}
            onChange={(e) => setInstructions(e.target.value)}
            placeholder="Add today's forecast from a weather search"
            className={cx(inputClass, "resize-y")}
          />
        </label>
        <div className="flex flex-wrap items-end gap-3">
          <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
            How often
            <select value={custom ? "" : schedule} onChange={(e) => setSchedule(e.target.value)} className={inputClass}>
              {presets.map((p) => (
                <option key={p.value} value={p.value}>
                  {p.label}
                </option>
              ))}
              <option value="">Custom (cron)</option>
            </select>
          </label>
          {custom && (
            <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
              Cron expression
              <input required value={schedule} onChange={(e) => setSchedule(e.target.value)} placeholder="0 9 * * *" className={cx(inputClass, "font-mono")} />
            </label>
          )}
          <div className="ml-auto flex gap-2">
            {app.schedule && (
              <button type="button" disabled={saving} onClick={() => send("")} className="h-10 rounded-[10px] border border-line bg-surface px-3 text-sm font-semibold">
                Stop refreshing
              </button>
            )}
            <IconButton type="submit" icon="save" label="Save schedule" tone="primary" disabled={saving} />
          </div>
        </div>
        <div className="text-xs text-muted">Refreshes run unattended, with times in {userZone()}. Tools set to ask wait for your approval.</div>
        {error && <div className="text-sm font-semibold text-err">{error}</div>}
      </form>
    </Card>
  );
}
