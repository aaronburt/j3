import { useCallback, useEffect, useState, type ReactNode } from "react";
import { ApiError, getUpdate, postUpdate, type UpdateJSON } from "./api";
import { running, sentence, updateSteps, updateView } from "./updates";
import { Card, cx } from "./ui";

const releases = "https://github.com/aaronburt/j3/releases/tag/v";
const setupGuide = "https://github.com/aaronburt/j3#updating-from-jammy-optional";
const commands = "git pull\ndocker compose pull\ndocker compose up -d";

function Head({ dot, children }: { dot?: string; children: ReactNode }) {
  return (
    <h3 className="m-0 flex items-center gap-2.5 text-base font-semibold">
      {dot && <span aria-hidden="true" className={cx("size-2.5 flex-none rounded-full", dot)} />}
      {children}
    </h3>
  );
}

const Note = ({ children }: { children: ReactNode }) => <p className="m-0 text-sm text-muted">{children}</p>;

const Buttons = ({ children }: { children: ReactNode }) => <div className="flex flex-wrap items-center gap-2.5">{children}</div>;

function Action({ primary, onClick, disabled, children }: { primary?: boolean; onClick: () => void; disabled?: boolean; children: ReactNode }) {
  return (
    <button type="button" className={cx("btn min-h-11", primary && "primary")} onClick={onClick} disabled={disabled}>
      {children}
    </button>
  );
}

const WhatsNew = ({ version }: { version: string }) => (
  <a className="text-sm font-semibold text-accent" href={releases + encodeURIComponent(version)} target="_blank" rel="noreferrer">
    What's new
  </a>
);

export function UpdatesCard() {
  // at is when data was read, in seconds.
  const [{ data, at }, setRead] = useState<{ data: UpdateJSON | null; at: number }>({ data: null, at: 0 });
  const [error, setError] = useState("");
  const [confirming, setConfirming] = useState(false);
  const [sending, setSending] = useState(false);
  const [copied, setCopied] = useState(false);
  const [watched, setWatched] = useState<number | null>(null);

  const take = useCallback((next: UpdateJSON) => {
    if (next.status && next.status.phase !== "idle") setWatched(next.status.started_at ?? null);
    // The updater can be silent for a moment while Jammy restarts.
    setRead((before) => (running(before.data) && !next.enabled ? before : { data: next, at: Date.now() / 1000 }));
    setError("");
  }, []);
  const failed = useCallback(() => setError("Could not check for updates."), []);

  useEffect(() => {
    getUpdate().then(take, failed);
  }, [take, failed]);

  const busy = running(data);
  useEffect(() => {
    if (!busy) return;
    // Requests fail while Jammy restarts; keep asking.
    const timer = setInterval(() => void getUpdate().then(take, () => {}), 2000);
    return () => clearInterval(timer);
  }, [busy, take]);

  const start = async (force: boolean) => {
    setSending(true);
    setError("");
    try {
      const status = await postUpdate(force);
      setWatched(status.started_at ?? null);
      setConfirming(false);
      setRead((before) => ({ ...before, data: before.data && { ...before.data, status } }));
    } catch (err) {
      if (!force && err instanceof ApiError && err.message.includes("replying")) setConfirming(true);
      else setError(err instanceof ApiError ? sentence(err.message) : "Could not start the update.");
    } finally {
      setSending(false);
    }
  };

  const check = () => void getUpdate(true).then(take, failed);

  const body = () => {
    if (!data) return !error && <Note>Checking for updates…</Note>;
    if (confirming) {
      return (
        <>
          <Head dot="bg-warn">Jammy is replying to a chat</Head>
          <Note>Updating now cuts that reply off.</Note>
          <Buttons>
            <Action primary onClick={() => setConfirming(false)}>
              Wait
            </Action>
            <Action onClick={() => void start(true)} disabled={sending}>
              Update anyway
            </Action>
          </Buttons>
        </>
      );
    }
    const view = updateView(data, watched, at);
    switch (view.kind) {
      case "off":
        return (
          <>
            <Head>Jammy {data.current}</Head>
            <Note>To update from here, turn the updater on once on your server. It gets control of Docker there.</Note>
            <Buttons>
              <a className="btn flex min-h-11 items-center no-underline" href={setupGuide} target="_blank" rel="noreferrer">
                How to turn it on
              </a>
            </Buttons>
          </>
        );
      case "source":
        return (
          <>
            <Head>Jammy, built from source</Head>
            <Note>Update it on your server, the same way you built it.</Note>
          </>
        );
      case "unknown":
      case "current":
        return (
          <>
            <Head dot={view.kind === "current" ? "bg-ok" : "bg-warn"}>
              {view.kind === "current" ? `Jammy ${data.current} is up to date` : `Jammy ${data.current}`}
            </Head>
            <Note>{view.kind === "current" ? "Jammy checks for new versions every hour." : "Could not reach GitHub to check for a new version."}</Note>
            <Buttons>
              <Action onClick={check}>Check again</Action>
            </Buttons>
          </>
        );
      case "available":
        return (
          <>
            <Head dot="bg-accent">Jammy {view.latest} is ready</Head>
            <Note>You have {data.current}. Jammy will be away for a few seconds. Your data is backed up first.</Note>
            <Buttons>
              <Action primary onClick={() => void start(false)} disabled={sending}>
                Update now
              </Action>
              <WhatsNew version={view.latest} />
            </Buttons>
          </>
        );
      case "running":
        return (
          <>
            <Head>{view.goingBack ? "The update failed. Going back" : `Updating${view.to && ` to ${view.to}`}`}</Head>
            {!view.goingBack && (
              <ol className="m-0 flex list-none flex-col gap-1.5 p-0 text-sm">
                {updateSteps.map((step, i) => (
                  <li
                    key={step}
                    aria-current={i === view.step ? "step" : undefined}
                    className={cx("flex items-center gap-2.5", i === view.step && "font-semibold", i > view.step && "text-muted")}
                  >
                    <span aria-hidden="true" className={cx("w-4", i < view.step ? "text-ok" : i === view.step ? "text-accent" : "text-muted")}>
                      {i < view.step ? "✓" : i === view.step ? "●" : "○"}
                    </span>
                    {step}
                  </li>
                ))}
              </ol>
            )}
            <Note>Keep this page open or come back later. It reconnects by itself.</Note>
          </>
        );
      case "done":
        return (
          <>
            <Head dot="bg-ok">Updated to {view.to}</Head>
            <Note>Tools installed in the sandbox outside /workspace were reset.</Note>
            <Buttons>
              <Action primary onClick={() => window.location.reload()}>
                Reload page
              </Action>
              <WhatsNew version={view.to} />
            </Buttons>
          </>
        );
      case "failed":
        return (
          <>
            <Head dot="bg-err">Still on {data.current}</Head>
            <Note>{sentence(view.message)}</Note>
            <Buttons>
              <Action onClick={() => void start(false)} disabled={sending}>
                Try again
              </Action>
            </Buttons>
          </>
        );
      case "server":
        return (
          <>
            <Head dot="bg-warn">{view.latest} has to be updated on the server</Head>
            <Note>It also changes docker-compose.yml. In your Jammy folder, run:</Note>
            <pre className="m-0 whitespace-pre-wrap rounded-xl bg-code p-3 text-[13px] text-codefg">{commands}</pre>
            {/* Browsers only allow copying over HTTPS or on localhost. */}
            {navigator.clipboard && (
              <Buttons>
                <Action onClick={() => void navigator.clipboard.writeText(commands).then(() => setCopied(true))}>
                  {copied ? "Copied" : "Copy commands"}
                </Action>
              </Buttons>
            )}
          </>
        );
    }
  };

  return (
    <Card className="min-w-0 basis-full">
      <div className="px-4 py-3.5 font-bold">Updates</div>
      <div aria-live="polite" className="flex flex-col gap-3 px-4 pb-4">
        {body()}
        {error && (
          <div role="alert" className="text-xs text-err">
            {error}
          </div>
        )}
      </div>
    </Card>
  );
}
