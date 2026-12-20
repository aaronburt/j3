import { useEffect, useState } from "react";
import { ApiError, deleteSecret, getSecrets, type SecretJSON } from "./api";
import { secretPlaceholder } from "./messages";
import { SecretForm } from "./SecretForm";
import { Card, Row } from "./ui";

export function SecretsCard() {
  const [secrets, setSecrets] = useState<SecretJSON[] | null>(null);
  const [adding, setAdding] = useState(false);
  const [error, setError] = useState("");

  const load = () => getSecrets().then(setSecrets, () => setError("Could not load secrets."));

  useEffect(() => {
    void getSecrets().then(setSecrets, () => {});
  }, []);

  const remove = async (name: string) => {
    setError("");
    try {
      setSecrets(await deleteSecret(name));
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not delete the secret.");
    }
  };

  return (
    <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
      <div className="flex items-center justify-between gap-2 px-4 py-3.5">
        <span className="font-bold">Secrets</span>
        <button type="button" className="text-[11px] font-semibold text-muted hover:text-ink" onClick={() => setAdding((v) => !v)}>
          {adding ? "Close" : "+ Secret"}
        </button>
      </div>
      <div className="px-4 pb-3 text-xs text-muted">
        Keys the model can use but never see. It refers to one as <code className="font-mono">{secretPlaceholder("NAME")}</code> in{" "}
        <code className="font-mono">http_request</code>; Jammy swaps in the value, only for the hosts you allow, and masks it in
        replies. You can also type <code className="font-mono">@secret</code> in the chat box.
      </div>
      {adding && (
        <SecretForm
          className="px-4 pb-3"
          onCancel={() => setAdding(false)}
          onSaved={() => {
            setAdding(false);
            void load();
          }}
        />
      )}
      {secrets?.length === 0 && !adding && <div className="px-4 pb-3 text-xs text-muted">No secrets yet.</div>}
      {secrets?.map((s) => (
        <Row key={s.name} className="flex-wrap">
          <div className="flex min-w-0 flex-1 flex-col gap-0.5">
            <b className="font-mono text-xs">
              <span aria-hidden>🔒 </span>
              {s.name} <span className="font-normal text-muted">{s.hint}</span>
            </b>
            <span className="truncate text-[11px] text-muted">Hidden from the model · {s.hosts.join(", ")}</span>
          </div>
          <button type="button" className="text-[11px] font-semibold text-err" onClick={() => void remove(s.name)}>
            Delete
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
