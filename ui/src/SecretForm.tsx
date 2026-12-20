import { useState, type FormEvent } from "react";
import { ApiError, putSecret } from "./api";
import { parseHosts } from "./messages";
import { cx, inputClass } from "./ui";

export const SECRET_HIDDEN_NOTE = "Hidden from the model. It sees only the name and can use the value only for the hosts you allow.";

/** Add-a-secret form shared by Settings and the chat's @secret bar. */
export function SecretForm({
  onSaved,
  onCancel,
  className,
}: {
  onSaved: (name: string) => void;
  onCancel?: () => void;
  className?: string;
}) {
  const [name, setName] = useState("");
  const [value, setValue] = useState("");
  const [hosts, setHosts] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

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
      <div className="flex flex-wrap gap-2">
        <input
          aria-label="Secret name"
          placeholder="NAME (e.g. GEMINI_KEY)"
          value={name}
          onChange={(e) => setName(e.target.value)}
          className={cx(inputClass, "min-w-0 flex-1 basis-[140px] font-mono text-xs")}
          autoFocus
        />
        <input
          aria-label="Secret value"
          type="password"
          placeholder="Value (never shown again)"
          value={value}
          onChange={(e) => setValue(e.target.value)}
          autoComplete="new-password"
          className={cx(inputClass, "min-w-0 flex-[2] basis-[180px] font-mono text-xs")}
        />
        <input
          aria-label="Allowed hosts"
          placeholder="Allowed hosts: api.example.com, *.example.com"
          value={hosts}
          onChange={(e) => setHosts(e.target.value)}
          className={cx(inputClass, "min-w-0 flex-[2] basis-[200px] font-mono text-xs")}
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
