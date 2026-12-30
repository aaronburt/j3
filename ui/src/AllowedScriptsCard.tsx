import { useEffect, useState } from "react";
import { ApiError, deleteAllowedScript, listAllowedScripts, type AllowedScriptJSON } from "./api";
import { Card, Row } from "./ui";

const added = (iso: string) => new Date(iso).toLocaleDateString(undefined, { day: "numeric", month: "short" });

/** The scripts answered with "Always allow", each removable. */
export function AllowedScriptsCard() {
  const [scripts, setScripts] = useState<AllowedScriptJSON[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    listAllowedScripts().then(setScripts, (err: unknown) => setError(err instanceof ApiError ? err.message : "Could not load allowed scripts."));
  }, []);

  const remove = async (hash: string) => {
    setBusy(true);
    setError("");
    try {
      await deleteAllowedScript(hash);
      setScripts(await listAllowedScripts());
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not remove the script.");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
      <div className="px-4 py-3.5 font-bold">Always allowed scripts</div>
      {!scripts && !error && <div className="px-4 pb-3.5 text-xs text-muted">Loading…</div>}
      {scripts?.length === 0 && <Row className="text-xs text-muted">Nothing yet. Jammy asks each time.</Row>}
      {scripts?.map((s) => (
        <Row key={s.hash}>
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <span className="break-words">{s.label}</span>
            <span className="text-[11px] text-muted">Allowed {added(s.added_at)}</span>
          </div>
          <button type="button" className="pbtn" disabled={busy} aria-label={`Remove ${s.label}`} onClick={() => void remove(s.hash)}>
            Remove
          </button>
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
