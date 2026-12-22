import { useEffect, useState, type FormEvent } from "react";
import { ApiError, getNotifications, putNotifications, testNotification, type NotificationsJSON } from "./api";
import { Card, inputClass } from "./ui";

export function NotificationsCard() {
  const [url, setUrl] = useState("");
  const [token, setToken] = useState("");
  const [publicUrl, setPublicUrl] = useState("");
  const [saved, setSaved] = useState<NotificationsJSON | null>(null);
  const [note, setNote] = useState("");
  const [error, setError] = useState("");

  const show = (n: NotificationsJSON) => {
    setSaved(n);
    setUrl(n.url);
    // Offer the address in use now; it is what a notification should open.
    setPublicUrl(n.public_url || window.location.origin);
    setToken("");
  };

  useEffect(() => {
    getNotifications().then(show, () => setError("Could not load notification settings."));
  }, []);

  const attempt = async (action: () => Promise<string>) => {
    setError("");
    setNote("");
    try {
      setNote(await action());
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Something went wrong.");
    }
  };

  const save = (e: FormEvent) => {
    e.preventDefault();
    void attempt(async () => {
      show(await putNotifications({ url, public_url: publicUrl, ...(token ? { token } : {}) }));
      return "Saved.";
    });
  };

  return (
    <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
      <div className="px-4 py-3.5 font-bold">Notifications</div>
      <div className="px-4 pb-3 text-xs text-muted">
        Get a push when Jammy needs your approval, finishes a reply after you've closed it, or a job reports or fails.
        Install the ntfy app, subscribe to a long random topic, and paste the topic address here. Messages name the job
        or tool only.
      </div>
      <form onSubmit={save} className="flex flex-col gap-3 px-4 pb-4">
        <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
          Topic address
          <input value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://ntfy.sh/your-long-random-topic" className={inputClass} />
        </label>
        <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
          Access token (optional)
          <input
            type="password"
            autoComplete="off"
            value={token}
            onChange={(e) => setToken(e.target.value)}
            placeholder={saved?.has_token ? "saved" : ""}
            className={inputClass}
          />
        </label>
        <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
          Jammy address to open from a notification
          <input value={publicUrl} onChange={(e) => setPublicUrl(e.target.value)} className={inputClass} />
        </label>
        <div className="flex items-center gap-2">
          <button type="submit" className="h-10 rounded-[10px] border border-transparent bg-accent px-3 font-semibold text-on">
            Save
          </button>
          <button
            type="button"
            disabled={!saved?.url}
            className="h-10 rounded-[10px] border border-line bg-surface px-3 font-semibold disabled:opacity-40"
            onClick={() => void attempt(async () => (await testNotification(), "Test sent."))}
          >
            Send test
          </button>
          {note && <span className="text-xs text-ok">{note}</span>}
        </div>
        {error && (
          <div role="alert" className="text-xs text-err">
            {error}
          </div>
        )}
      </form>
    </Card>
  );
}
