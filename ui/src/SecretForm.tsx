import { useEffect, useState, type FormEvent } from "react";
import { ApiError, getSecrets, putSecret, type SecretJSON } from "./api";
import { parseHosts } from "./messages";
import { cx, inputClass } from "./ui";

export const SECRET_HIDDEN_NOTE = "Hidden from the model. It sees only the name and can use the value only for the hosts you allow.";

/** Add-a-secret form shared by Settings and the chat's @secret bar. */
export function SecretForm({
  onSaved,
  onPick,
  onCancel,
  className,
}: {
  onSaved: (name: string) => void;
  /** When set, existing secrets are offered as chips; choosing one calls this. */
  onPick?: (name: string) => void;
  onCancel?: () => void;
  className?: string;
}) {
  const [name, setName] = useState("");
  const [value, setValue] = useState("");
  const [hosts, setHosts] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [existing, setExisting] = useState<SecretJSON[]>([]);

  useEffect(() => {
    if (!onPick) return;
    void getSecrets().then(setExisting, () => {});
  }, [onPick]);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setError("");
    setBusy(true);
    try {
      await putSecret(name.trim(), parseHosts(hosts), value);
      setValue("");
      onSaved(name.trim());
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not save the secret.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <form onSubmit={(e) => void submit(e)} className={cx("flex flex-col gap-2", className)} autoComplete="off">
      <div className="flex items-center gap-2 text-[11px] text-muted">
        <span aria-hidden>🔒</span>
        <span>{SECRET_HIDDEN_NOTE}</span>
      </div>
      {onPick && existing.length > 0 && (
        <div role="group" aria-label="Existing secrets" className="flex flex-wrap items-center gap-1.5">
          <span className="text-[11px] font-semibold text-muted">Use existing:</span>
          {existing.map((s) => (
            <button
              key={s.name}
              type="button"
              title={`Insert ${s.name} (${s.hosts.join(", ")})`}
              onClick={() => onPick(s.name)}
              className="secret-chip rounded-full border border-line px-2.5 py-1 font-mono text-xs"
            >
              🔒 {s.name}
            </button>
          ))}
        </div>
      )}
      <div className="flex min-w-0 flex-wrap gap-2">
        <input
          aria-label="Secret name"
          placeholder="Name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          className={cx(inputClass, "min-w-0 flex-1 basis-[110px] font-mono text-xs")}
          autoFocus
        />
        <input
          aria-label="Secret value"
          type="password"
          placeholder="Value (never shown again)"
          value={value}
          onChange={(e) => setValue(e.target.value)}
          autoComplete="new-password"
          className={cx(inputClass, "min-w-0 flex-[2] basis-[130px] font-mono text-xs")}
        />
        <input
          aria-label="Allowed hosts"
          placeholder="Allowed hosts: api.example.com, *.example.com"
          value={hosts}
          onChange={(e) => setHosts(e.target.value)}
          className={cx(inputClass, "min-w-0 flex-[2] basis-[150px] font-mono text-xs")}
        />
      </div>
      {error && (
        <div role="alert" className="text-xs text-err">
          {error}
        </div>
      )}
      <div className="flex gap-2">
        <button
          type="submit"
          disabled={busy || !name.trim() || !value || parseHosts(hosts).length === 0}
          className="rounded-[10px] bg-accent px-3 py-1.5 text-xs font-semibold text-on disabled:opacity-50"
        >
          Save secret
        </button>
        {onCancel && (
          <button type="button" onClick={onCancel} className="rounded-[10px] border border-line px-3 py-1.5 text-xs font-semibold">
            Cancel
          </button>
        )}
      </div>
    </form>
  );
}
