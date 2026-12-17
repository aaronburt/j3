import { useState } from "react";
import type { Skill } from "./api";
import { Card, IconButton, Pill, Row, cx, inputClass } from "./ui";

const LIMIT = 8192;

export function Brain({ snap }: { snap: { soul: string; memory: string; skills: Skill[] } }) {
  const [soul, setSoul] = useState(snap.soul);
  const [mem, setMem] = useState(snap.memory);
  const bytes = new TextEncoder().encode(mem).length;
  const pct = Math.min(100, Math.round((bytes / LIMIT) * 100));
  const over = bytes > LIMIT;
  const near = bytes > LIMIT * 0.8;
  const tone = over ? "text-err" : near ? "text-warn" : "text-ok";
  const bar = over ? "bg-err" : near ? "bg-warn" : "bg-ok";

  return (
    <div className="flex min-h-0 flex-1 flex-wrap content-start gap-5 overflow-auto p-4 md:p-6">
      <Card className="flex flex-1 basis-[340px] flex-col gap-2.5 p-4">
        <div className="flex items-center gap-2.5">
          <div className="font-bold">SOUL.md</div>
          <Pill>read-only to the agent</Pill>
        </div>
        <div className="text-[13px] text-muted">Default persona. Only you can edit this.</div>
        <textarea aria-label="SOUL.md" rows={10} value={soul} onChange={(e) => setSoul(e.target.value)} className={cx(inputClass, "font-mono")} />
        <div>
          <IconButton icon="save" label="Save" tone="primary" />
        </div>
      </Card>
      <Card className="flex flex-1 basis-[340px] flex-col gap-2.5 p-4">
        <div className="flex items-center gap-2.5">
          <div className="font-bold">MEMORY.md</div>
          <Pill className={cx("ml-auto bg-line", tone)}>{(bytes / 1024).toFixed(1)} KB of 8 KB</Pill>
        </div>
        <div className="h-2 overflow-hidden rounded-full bg-line">
          <div className={cx("h-full", bar)} style={{ width: `${pct}%` }} />
        </div>
        <div className={cx("text-[13px]", tone)}>
          {over ? "Over the soft cap. The agent will be asked to consolidate." : near ? "Close to the 8 KB cap." : "Plenty of room."}
        </div>
        <textarea aria-label="MEMORY.md" rows={10} value={mem} onChange={(e) => setMem(e.target.value)} className={cx(inputClass, "font-mono")} />
        <div>
          <IconButton icon="save" label="Save" tone="primary" />
        </div>
      </Card>
      <Card className="basis-full">
        <div className="flex flex-wrap items-center gap-x-2.5 px-4 py-3.5">
          <div className="font-bold">Skills</div>
          <span className="text-[13px] text-muted">Only the index is in the prompt; full text loads on demand.</span>
          <IconButton icon="plus" label="New skill" className="ml-auto" />
        </div>
        {snap.skills.map((k) => (
          <Row key={k.name}>
            <span className="min-w-36 font-mono font-semibold">{k.name}</span>
            <span className="hidden flex-1 text-muted sm:block">{k.desc}</span>
            <IconButton icon="edit" label={`Edit ${k.name}`} className="ml-auto sm:ml-0" />
          </Row>
        ))}
      </Card>
    </div>
  );
}
