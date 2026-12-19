import { useEffect, useState } from "react";
import { ApiError, getSSHHosts, putSSHApprovals, type SSHApproval, type SSHStatusJSON } from "./api";
import { Card, Row, cx, inputClass } from "./ui";

const approvalLabels: { value: SSHApproval; label: string }[] = [
  { value: "", label: "Smart (classifier checks each command)" },
  { value: "ask", label: "Always ask me" },
  { value: "auto", label: "Never ask (trusted)" },
];

export function approvalsOf(status: SSHStatusJSON): Record<string, SSHApproval> {
  const out: Record<string, SSHApproval> = {};
  for (const h of status.hosts) {
    if (h.approval === "ask" || h.approval === "auto") out[h.name] = h.approval;
  }
  return out;
}

export function SSHCard() {
  const [status, setStatus] = useState<SSHStatusJSON | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const load = async () => {
    try {
      setStatus(await getSSHHosts());
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not load SSH hosts.");
    }
  };

  useEffect(() => {
    void getSSHHosts().then(setStatus, () => {});
  }, []);

  const setApproval = async (name: string, value: SSHApproval) => {
    if (!status) return;
    setError("");
    const next = { ...approvalsOf(status) };
    if (value) next[name] = value;
    else delete next[name];
    setBusy(true);
    try {
      await putSSHApprovals(next);
      await load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not update approval.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
      <div className="flex items-center justify-between gap-2 px-4 py-3.5">
        <span className="font-bold">Trusted SSH hosts</span>
        <button
          type="button"
          className="text-[11px] font-semibold text-muted hover:text-ink disabled:opacity-50"
          disabled={busy || !status?.enabled}
          onClick={() => void load()}
        >
          Refresh
        </button>
      </div>
      {!status && <div className="px-4 pb-3 text-xs text-muted">Loading…</div>}
      {status && !status.enabled && (
        <div className="px-4 pb-3.5 text-xs text-muted">
          Off. SSH runs in its own optional container (gossh-mcp), so keys never enter Jammy. To turn it on, list your
          hosts in <code className="font-mono">gossh/gossh.json</code>, set <code className="font-mono">JAMMY_SSH_URL</code>,{" "}
          <code className="font-mono">JAMMY_SSH_SECRET</code> and <code className="font-mono">COMPOSE_PROFILES=ssh</code> in{" "}
          <code className="font-mono">.env</code>, then run <code className="font-mono">docker compose up -d</code>. See the
          README.
        </div>
      )}
      {status?.enabled && status.error && (
        <div role="alert" className="px-4 pb-3 text-xs text-err">
          The SSH container is not reachable: {status.error}
        </div>
      )}
      {status?.enabled && !status.error && status.hosts.length === 0 && (
        <div className="px-4 pb-3 text-xs text-muted">The SSH container has no logins configured.</div>
      )}
      {status?.enabled && (
        <div className="px-4 pb-3 text-xs text-muted">
          Hosts come from the SSH container&apos;s config. Choose how Jammy approves commands on each one.
        </div>
      )}
      {status?.hosts.map((h) => (
        <Row key={h.name} className="flex-wrap">
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <b className="font-mono text-xs">{h.name}</b>
            {h.description && <span className="truncate text-[11px] text-muted">{h.description}</span>}
          </div>
          <select
            aria-label={`Approval for ${h.name}`}
            value={h.approval ?? ""}
            disabled={busy}
            onChange={(e) => void setApproval(h.name, e.target.value as SSHApproval)}
            className={cx(inputClass, "w-auto max-w-[200px] text-xs")}
          >
            {approvalLabels.map((o) => (
              <option key={o.value} value={o.value}>
                {o.label}
              </option>
            ))}
          </select>
        </Row>
      ))}
      {error && (
        <div role="alert" className="px-4 pb-3 text-xs text-err">
          {error}
        </div>
      )}
    </Card>
  );
}
