import { useEffect, useState } from "react";
import { ApiError, addAllow, listAllow, listAudit, removeAllow, type AllowEntry, type AuditEntry } from "./api";
import { Icon } from "./icons";
import { relativeTime } from "./time";
import { cx, inputClass } from "./ui";

function allowedBy(entries: AllowEntry[], host: string): boolean {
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
    <div className="network">
      {loadError && (
        <div role="alert" className="screen-error">
          {loadError}
        </div>
      )}
      {actionError && (
        <div role="alert" className="screen-error">
          {actionError}
        </div>
      )}
      <section className="flat-card network-card">
        <h2>Blocked and recent requests</h2>
        <div className="network-requests">
          {audit.length === 0 && <div className="network-note">No requests yet.</div>}
          {audit.map((e) => (
            <div key={e.id} className="network-row">
              <span className="network-host">
                <span title={`${e.method} ${e.domain}`}>{e.domain}</span>
                <small className={e.allowed ? undefined : "blocked"}>
                  {e.allowed ? "Allowed" : "Blocked"}, {relativeTime(e.created_at) || "now"} · {e.source || "workspace"}
                </small>
              </span>
              {!e.allowed &&
                (allowedBy(allow, e.domain) ? (
                  <span className="network-note">Now allowed</span>
                ) : (
                  <button type="button" className="pbtn" aria-label={`Allow ${e.domain}`} onClick={() => add(e.domain, false)}>
                    Allow
                  </button>
                ))}
            </div>
          ))}
        </div>
      </section>
      <section className="flat-card network-card">
        <h2>Allowed sites</h2>
        <form
          className="network-add"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          <input
            value={draft}
            onChange={(e) => {
              setDraft(e.target.value);
              setActionError("");
            }}
            aria-label="Site to allow"
            placeholder="example.com or *.example.com"
            autoComplete="off"
            className={cx(inputClass, "min-w-0 font-mono")}
          />
          <button type="submit" className="pbtn primary" disabled={!draft.trim()}>
            Add
          </button>
        </form>
        {allow.map((a) => (
          <div key={a.domain} className="network-row">
            <span className="network-host">
              <span>{a.domain}</span>
            </span>
            <span className="network-note">{a.added_by}</span>
            <button type="button" className="round-btn" aria-label={`Stop allowing ${a.domain}`} title="Remove" onClick={() => remove(a.domain)}>
              <Icon name="x" size={16} />
            </button>
          </div>
        ))}
        <p className="network-note">The workspace has no direct internet. Only these sites get through.</p>
        <p className="network-warn">github.com is not in the default list. Allowing it also allows pushing data out, because paths cannot be filtered.</p>
      </section>
    </div>
  );
}
