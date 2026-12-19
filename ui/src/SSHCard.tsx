import { useEffect, useState } from "react";
import { ApiError, listSSHHosts, putSSHHosts, scanSSHHost, type SSHApproval, type SSHHostJSON } from "./api";
import { Card, IconButton, Row, cx, inputClass } from "./ui";

const approvalLabels: { value: SSHApproval; label: string }[] = [
  { value: "", label: "Smart (classifier checks each command)" },
  { value: "ask", label: "Always ask me" },
  { value: "auto", label: "Never ask (trusted)" },
];

export function parsePort(raw: string): number | undefined | null {
  const t = raw.trim();
  if (!t) return undefined;
  if (!/^\d+$/.test(t)) return null;
  const n = Number(t);
  return n >= 1 && n <= 65535 ? n : null;
}

export function SSHCard() {
  const [hosts, setHosts] = useState<SSHHostJSON[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [host, setHost] = useState("");
  const [port, setPort] = useState("");
  const [user, setUser] = useState("");
  const [privateKey, setPrivateKey] = useState("");
  const [hostKey, setHostKey] = useState("");
  const [fingerprint, setFingerprint] = useState("");

  useEffect(() => {
    void listSSHHosts().then(setHosts, () => {});
  }, []);

  const fail = (err: unknown, fallback: string) => setError(err instanceof ApiError ? err.message : fallback);

  const handleScan = async () => {
    setError("");
    setNotice("");
    const p = parsePort(port);
    if (p === null) {
      setError("Port must be between 1 and 65535.");
      return;
    }
    setBusy(true);
    try {
      const res = await scanSSHHost(host.trim(), p);
      setHostKey(res.host_key);
      setFingerprint(res.fingerprint);
    } catch (err) {
      setHostKey("");
      setFingerprint("");
      fail(err, "Could not read the host key.");
    } finally {
      setBusy(false);
    }
  };

  const handleSave = async () => {
    setError("");
    setNotice("");
    const p = parsePort(port);
    if (p === null) {
      setError("Port must be between 1 and 65535.");
      return;
    }
    const draft: SSHHostJSON = {
      name: name.trim(),
      description: description.trim() || undefined,
      host: host.trim(),
      port: p,
      user: user.trim(),
      private_key: privateKey,
      host_key: hostKey,
    };
    setBusy(true);
    try {
      const saved = await putSSHHosts([...hosts.filter((h) => h.name !== draft.name), draft]);
      setHosts(saved);
      setName("");
      setDescription("");
      setHost("");
      setPort("");
      setUser("");
      setPrivateKey("");
      setHostKey("");
      setFingerprint("");
      setNotice(`Trusted "${draft.name}".`);
    } catch (err) {
      fail(err, "Could not save SSH host.");
    } finally {
      setBusy(false);
    }
  };

  const update = async (next: SSHHostJSON[], failure: string) => {
    setError("");
    setNotice("");
    setBusy(true);
    try {
      setHosts(await putSSHHosts(next));
    } catch (err) {
      fail(err, failure);
    } finally {
      setBusy(false);
    }
  };

  const ready = name.trim() && host.trim() && user.trim() && privateKey.trim() && hostKey;

  return (
    <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
      <div className="px-4 py-3.5 font-bold">Trusted SSH hosts</div>
      <div className="px-4 pb-3 text-xs text-muted">
        Jammy can run commands on these machines with ssh_exec. Keys stay in core, encrypted at rest, and are never shown
        to the model or the workspace.
      </div>
      {hosts.length === 0 && <div className="px-4 pb-3 text-xs text-muted">No trusted hosts.</div>}
      {hosts.map((h) => (
        <Row key={h.name} className="flex-wrap">
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <b className="font-mono text-xs">{h.name}</b>
            <span className="truncate font-mono text-[11px] text-muted">
              {h.user}@{h.host}
              {h.port ? `:${h.port}` : ""}
            </span>
            {h.fingerprint && <span className="truncate font-mono text-[11px] text-muted">{h.fingerprint}</span>}
          </div>
          <select
            aria-label={`Approval for ${h.name}`}
            value={h.approval ?? ""}
            disabled={busy}
            onChange={(e) =>
              void update(
                hosts.map((x) => (x.name === h.name ? { ...x, approval: e.target.value as SSHApproval } : x)),
                "Could not update approval.",
              )
            }
            className={cx(inputClass, "w-auto max-w-[200px] text-xs")}
          >
            {approvalLabels.map((o) => (
              <option key={o.value} value={o.value}>
                {o.label}
              </option>
            ))}
          </select>
          <IconButton
            icon="trash"
            label={`Remove ${h.name}`}
            disabled={busy}
            onClick={() =>
              void update(
                hosts.filter((x) => x.name !== h.name),
                "Could not remove SSH host.",
              )
            }
          />
        </Row>
      ))}
      <div className="flex flex-col gap-2 border-t border-line px-4 py-3.5">
        <input value={name} onChange={(e) => setName(e.target.value)} placeholder="Name (lowercase, digits, - _)" className={cx(inputClass, "font-mono")} />
        <input value={description} onChange={(e) => setDescription(e.target.value)} placeholder="Description (shown to the model)" className={inputClass} />
        <div className="flex gap-2">
          <input value={host} onChange={(e) => setHost(e.target.value)} placeholder="Host or IP" className={cx(inputClass, "min-w-0 flex-1 font-mono")} />
          <input value={port} onChange={(e) => setPort(e.target.value)} placeholder="22" inputMode="numeric" className={cx(inputClass, "w-20 font-mono")} />
        </div>
        <input value={user} onChange={(e) => setUser(e.target.value)} placeholder="User" className={cx(inputClass, "font-mono")} />
        <textarea
          rows={3}
          value={privateKey}
          onChange={(e) => setPrivateKey(e.target.value)}
          placeholder="Private key (unencrypted OpenSSH or PEM). Use a limited user."
          className={cx(inputClass, "h-auto py-2 font-mono text-xs")}
        />
        <button
          type="button"
          disabled={busy || !host.trim()}
          onClick={() => void handleScan()}
          className="flex h-10 items-center justify-center rounded-[10px] border border-line font-semibold disabled:opacity-50"
        >
          Fetch host key
        </button>
        {fingerprint && (
          <div className="rounded-[10px] border border-line px-3 py-2 text-xs">
            <div className="text-muted">Confirm this fingerprint matches the server before trusting it:</div>
            <div className="break-all font-mono">{fingerprint}</div>
          </div>
        )}
        {error && (
          <div role="alert" className="text-xs text-err">
            {error}
          </div>
        )}
        {notice && <div className="text-xs text-ok">{notice}</div>}
        <button
          type="button"
          disabled={busy || !ready}
          onClick={() => void handleSave()}
          className="flex h-10 items-center justify-center rounded-[10px] bg-accent font-semibold text-on disabled:opacity-50"
        >
          Trust host
        </button>
      </div>
    </Card>
  );
}
