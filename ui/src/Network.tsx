import { useEffect, useState } from "react";
import { ApiError, addAllow, listAllow, listAudit, removeAllow, type AllowEntry, type AuditEntry } from "./api";
import { relativeTime } from "./time";
import { Card, IconButton, Pill, Row, cx, inputClass } from "./ui";

const DAY_MS = 24 * 60 * 60 * 1000;

export function blockedCount(audit: AuditEntry[]): number {
  const cutoff = Date.now() - DAY_MS;
  return audit.filter((a) => !a.allowed && Date.parse(a.created_at) >= cutoff).length;
}

export function allowedBy(entries: AllowEntry[], host: string): boolean {
  const h = host.toLowerCase().replace(/\.+$/, "");
  return entries.some((entry) => {
    const d = entry.domain.toLowerCase();
    if (d.startsWith("*.")) {
      const suffix = d.slice(2);
      return h.length > suffix.length + 1 && h.endsWith(`.${suffix}`);
    }
    return h === d;
  });
}

function errorText(err: unknown, fallback: string): string {
  return err instanceof ApiError ? err.message : fallback;
}

type Props = {
  audit: AuditEntry[];
  setAudit: (audit: AuditEntry[]) => void;
};

export function Network({ audit, setAudit }: Props) {
  const [allow, setAllow] = useState<AllowEntry[]>([]);
  const [draft, setDraft] = useState("");
  const [actionError, setActionError] = useState("");
  const [allowLoadError, setAllowLoadError] = useState("");
  const [auditLoadError, setAuditLoadError] = useState("");

  useEffect(() => {
    let cancel = false;
    const load = () => {
      listAllow().then(
        (rows) => {
          if (cancel) return;
          setAllow(rows);
          setAllowLoadError("");
        },
        (err: unknown) => {
          if (!cancel) setAllowLoadError(errorText(err, "Could not load allowlist."));
        },
      );
      listAudit(100).then(
        (rows) => {
          if (cancel) return;
          setAudit(rows);
          setAuditLoadError("");
        },
        (err: unknown) => {
          if (!cancel) setAuditLoadError(errorText(err, "Could not load audit feed."));
        },
      );
    };
    load();
    const timer = window.setInterval(load, 10000);
    return () => {
      cancel = true;
      window.clearInterval(timer);
    };
  }, [setAudit]);

  const loadError = allowLoadError || auditLoadError;

  const add = (raw: string, clearDraft: boolean) => {
    const d = raw.trim().toLowerCase();
    if (!d) return;
    addAllow(d).then(
      (entry) => {
        setActionError("");
        if (clearDraft) setDraft("");
        setAllow((rows) => (rows.some((r) => r.domain === entry.domain) ? rows : [...rows, entry].sort((a, b) => a.domain.localeCompare(b.domain))));
      },
      (err: unknown) => {
        setActionError(errorText(err, "Could not add domain."));
      },
    );
  };

  const remove = (domain: string) => {
    removeAllow(domain).then(
      () => {
        setActionError("");
        setAllow((rows) => rows.filter((r) => r.domain !== domain));
      },
      (err: unknown) => {
        setActionError(errorText(err, "Could not remove domain."));
      },
    );
  };

  const submit = () => add(draft, true);

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-5 overflow-auto p-3 sm:p-4 md:p-6">
      <div className="grid grid-cols-2 gap-3 sm:flex sm:flex-wrap">
        <Stat label="Proxy" value="172.30.0.2:3128" hint="internal network only" mono />
        <Stat label="Allowlisted domains" value={String(allow.length)} />
        <Stat label="Blocked (24h)" value={String(blockedCount(audit))} tone="text-err" />
        <Stat label="Direct internet" value="none from workspace" tone="text-ok" />
      </div>
      {loadError && (
        <div role="alert" className="rounded-xl border border-line bg-surface px-4 py-2.5 text-[13px] text-err">
          {loadError}
        </div>
      )}
      <div className="flex flex-wrap items-start gap-5">
        <Card className="min-w-0 flex-1 basis-full sm:basis-[380px]">
          <div className="px-4 py-3.5 font-bold">Egress allowlist</div>
          <div className="flex gap-2 px-4 pb-3.5">
            <label htmlFor="dom" className="sr-only">
              Domain
            </label>
            <input
              id="dom"
              value={draft}
              onChange={(e) => {
                setDraft(e.target.value);
                setActionError("");
              }}
              onKeyDown={(e) => e.key === "Enter" && submit()}
              placeholder="example.com or *.example.com"
              className={cx(inputClass, "min-w-0 font-mono")}
            />
            <IconButton icon="plus" label="Add domain" tone="primary" onClick={submit} />
          </div>
          {actionError && (
            <div role="alert" className="px-4 pb-3 text-[13px] text-err">
              {actionError}
            </div>
          )}
          {allow.map((a) => (
            <Row key={a.domain}>
              <span className="flex-1 truncate font-mono">{a.domain}</span>
              <Pill className="bg-line text-muted">{a.added_by}</Pill>
              <IconButton icon="trash" label={`Remove ${a.domain}`} onClick={() => remove(a.domain)} />
            </Row>
          ))}
          <div className="border-t border-line px-4 py-3 text-xs text-warn">
            github.com is not in the default list. Allowing it also allows pushing data out, because paths cannot be filtered.
          </div>
        </Card>
        <Card className="min-w-0 flex-1 basis-full sm:basis-[380px]">
          <div className="px-4 py-3.5 font-bold">Audit feed</div>
          {audit.map((e) => {
            const listed = allowedBy(allow, e.domain);
            return (
              <Row key={e.id}>
                <span className={cx("size-2 shrink-0 rounded-full", e.allowed ? "bg-ok" : "bg-err")} />
                <span className="min-w-0 flex-1 truncate font-mono">
                  {e.method} {e.domain}
                </span>
                <span className="hidden text-[11px] text-muted sm:inline">{e.source || "workspace"}</span>
                <span className="shrink-0 text-[11px] text-muted sm:text-xs">{relativeTime(e.created_at)}</span>
                {!e.allowed && !listed ? (
                  <IconButton icon="shield" label={`Allow ${e.domain}`} tone="primary" onClick={() => add(e.domain, false)} />
                ) : (
                  <span className="w-12 shrink-0 text-right text-xs font-semibold text-ok sm:w-14">allowed</span>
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
    <Card className="min-w-0 flex-1 basis-[180px] px-3 py-3 sm:px-4 sm:py-3.5">
      <div className="text-[11px] font-bold uppercase tracking-wider text-muted">{label}</div>
      <div className={cx("break-words text-base font-bold sm:text-lg", mono && "font-mono text-sm sm:text-base", tone)}>{value}</div>
      {hint && <div className="text-xs text-muted">{hint}</div>}
    </Card>
  );
}
