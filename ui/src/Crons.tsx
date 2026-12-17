import type { Cron } from "./api";
import { Card, IconButton, Row, Toggle, cx } from "./ui";

type Props = { crons: Cron[]; setEnabled: (id: string, v: boolean) => void };

export function Crons({ crons, setEnabled }: Props) {
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-auto p-4 md:p-6">
      <div className="flex items-center gap-3">
        <div className="text-muted">Headless runs. Tools set to ask are denied automatically so a job never hangs.</div>
        <IconButton icon="plus" label="New job" tone="primary" className="ml-auto" />
      </div>
      <Card>
        {crons.map((c, i) => (
          <Row key={c.id} className={cx("flex-wrap", i === 0 && "border-t-0")}>
            <Toggle on={c.enabled} label={`Enable ${c.name}`} onChange={(v) => setEnabled(c.id, v)} />
            <div className="min-w-[200px] flex-1">
              <div className="font-semibold">{c.name}</div>
              <div className="text-xs text-muted">{c.prompt}</div>
            </div>
            <span className="rounded-full bg-line px-2.5 py-0.5 font-mono text-xs font-semibold">{c.schedule}</span>
            <span className="text-xs text-muted">last run {c.last}</span>
            <span className={cx("rounded-full border border-line px-2.5 py-0.5 text-xs font-semibold", c.status === "ok" ? "text-ok" : "text-warn")}>
              {c.status}
            </span>
            <IconButton icon="open" label={`Open ${c.name} session`} />
          </Row>
        ))}
      </Card>
    </div>
  );
}
