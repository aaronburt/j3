import { useState } from "react";
import type { AllowEntry, AuditEntry } from "./api";
import { Card, IconButton, Pill, Row, cx, inputClass } from "./ui";

type Props = {
  allow: AllowEntry[];
  audit: AuditEntry[];
  addDomain: (d: string) => void;
  removeDomain: (d: string) => void;
};

export function Network({ allow, audit, addDomain, removeDomain }: Props) {
  const [draft, setDraft] = useState("");
  const blocked = audit.filter((a) => !a.ok).length;

  const add = () => {
    const d = draft.trim().toLowerCase();
    if (d) addDomain(d);
    setDraft("");
  };

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-auto p-4 md:p-6">
      <div className="flex flex-wrap gap-3">
        <Stat label="Proxy" value="172.30.0.2:3128" hint="internal network only" mono />
        <Stat label="Allowlisted domains" value={String(allow.length)} />
        <Stat label="Blocked (24h)" value={String(blocked)} tone="text-err" />
        <Stat label="Direct internet" value="none from workspace" tone="text-ok" />
      </div>
      <div className="flex flex-wrap items-start gap-5">
        <Card className="flex-1 basis-[380px]">
          <div className="px-4 py-3.5 font-bold">Egress allowlist</div>
          <div className="flex gap-2 px-4 pb-3.5">
            <label htmlFor="dom" className="sr-only">
              Domain
            </label>
            <input
              id="dom"
              value={draft}
              onChange={(e) => setDraft(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && add()}
              placeholder="example.com or *.example.com"
              className={cx(inputClass, "font-mono")}
            />
            <IconButton icon="plus" label="Add domain" tone="primary" onClick={add} />
          </div>
          {allow.map((a) => (
            <Row key={a.domain}>
              <span className="flex-1 truncate font-mono">{a.domain}</span>
              <Pill className="bg-line text-muted">{a.by}</Pill>
              <IconButton icon="trash" label={`Remove ${a.domain}`} onClick={() => removeDomain(a.domain)} />
            </Row>
          ))}
          <div className="border-t border-line px-4 py-3 text-xs text-warn">
            github.com is not in the default list. Allowing it also allows pushing data out, because paths cannot be filtered.
          </div>
        </Card>
        <Card className="flex-1 basis-[380px]">
          <div className="px-4 py-3.5 font-bold">Audit feed</div>
          {audit.map((e, i) => {
            const listed = allow.some((a) => a.domain === e.domain);
            return (
              <Row key={i}>
                <span className={cx("size-2 rounded-full", e.ok ? "bg-ok" : "bg-err")} />
                <span className="min-w-0 flex-1 truncate font-mono">
                  {e.method} {e.domain}
                </span>
                <span className="text-xs text-muted">{e.when}</span>
                {!e.ok && !listed ? (
                  <IconButton icon="shield" label={`Allow ${e.domain}`} tone="primary" onClick={() => addDomain(e.domain)} />
                ) : (
                  <span className="w-14 text-right text-xs font-semibold text-ok">allowed</span>
                )}
              </Row>
            );
          })}
        </Card>
      </div>
    </div>
  );
}

function Stat({ label, value, hint, tone, mono }: { label: string; value: string; hint?: string; tone?: string; mono?: boolean }) {
  return (
    <Card className="flex-1 basis-[180px] px-4 py-3.5">
      <div className="text-[11px] font-bold uppercase tracking-wider text-muted">{label}</div>
      <div className={cx("text-lg font-bold", mono && "font-mono text-base", tone)}>{value}</div>
      {hint && <div className="text-xs text-muted">{hint}</div>}
    </Card>
  );
}
