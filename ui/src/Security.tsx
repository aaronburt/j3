import { useCallback, useEffect, useState, type FormEvent } from "react";
import { renderSVG } from "uqr";
import {
  confirmTOTP,
  createKey,
  disableTOTP,
  getAccount,
  newRecoveryCodes,
  putAccount,
  removePasskey,
  revokeKey,
  rotateKey,
  signOutDevice,
  startTOTP,
  type AccountJSON,
  type APIKeyJSON,
  type Scope,
} from "./account";
import { AccountForm } from "./AccountForm";
import { ApiError } from "./api";
import { Field } from "./Field";
import { addPasskey, passkeysSupported } from "./passkeys";
import { relativeTime } from "./time";
import { Card, inputClass, Row } from "./ui";

const ago = (seconds: number) => (seconds ? relativeTime(new Date(seconds * 1000).toISOString()) : "never");
const day = (seconds: number) => new Date(seconds * 1000).toLocaleDateString();

const scopeLabels: Record<Scope, string> = {
  full: "Full access",
  chat: "Chat only",
  read: "Read only",
};

const linkButton = "text-[11px] font-semibold";

type Ask = { title: string; run: (password: string) => Promise<void> };

/** Asks for the current password before a change to how the owner signs in. */
function Confirm({ ask, onClose }: { ask: Ask; onClose: () => void }) {
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!password || pending) return;
    setPending(true);
    setError("");
    try {
      await ask.run(password);
      onClose();
    } catch (err) {
      setError(err instanceof Error && err.name !== "NotAllowedError" ? err.message : "That was cancelled.");
      setPending(false);
    }
  };

  return (
    <div className="confirm-backdrop" onKeyDown={(e) => e.key === "Escape" && onClose()}>
      <form className="confirm-box" role="dialog" aria-modal="true" aria-label={ask.title} onSubmit={(e) => void submit(e)}>
        <b>{ask.title}</b>
        <Field label="Your password" type="password" autoFocus autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
        {error && (
          <p className="login-error" role="alert">
            {error}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <button type="button" className="btn" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="btn primary" disabled={!password || pending}>
            Confirm
          </button>
        </div>
      </form>
    </div>
  );
}

/** A value shown once: a new API key or a set of recovery codes. */
function Once({ title, note, value, onDone }: { title: string; note: string; value: string; onDone: () => void }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="flex flex-col gap-2 border-t border-line px-4 py-3.5">
      <b className="text-sm">{title}</b>
      <span className="text-xs text-muted">{note}</span>
      <pre className="m-0 overflow-x-auto whitespace-pre-wrap break-all rounded-[10px] bg-soft p-3 font-mono text-xs">{value}</pre>
      <div className="flex gap-2">
        <button type="button" className="btn" onClick={() => void navigator.clipboard?.writeText(value).then(() => setCopied(true))}>
          {copied ? "Copied" : "Copy"}
        </button>
        <button type="button" className="btn primary" onClick={onDone}>
          I've saved it
        </button>
      </div>
    </div>
  );
}

type CardProps = {
  account: AccountJSON;
  reload: () => void;
  ask: (title: string, run: (password: string) => Promise<void>) => void;
  report: (err: unknown) => void;
};

function SignInCard({ account, reload, ask, report }: CardProps) {
  const [editing, setEditing] = useState(false);
  const [setup, setSetup] = useState<{ secret: string; uri: string } | null>(null);
  const [code, setCode] = useState("");
  const [recovery, setRecovery] = useState<string[] | null>(null);

  const turnOn = () => ask("Turn on authenticator codes", async (password) => setSetup(await startTOTP(password)));

  const finishSetup = async (e: FormEvent) => {
    e.preventDefault();
    try {
      const { recovery_codes } = await confirmTOTP(code.trim());
      setSetup(null);
      setCode("");
      setRecovery(recovery_codes);
      reload();
    } catch (err) {
      report(err);
    }
  };

  if (!account.account) {
    return (
      <Card className="flex min-w-0 flex-1 basis-full flex-col gap-2.5 p-4 sm:basis-[360px]">
        <div className="font-bold">Sign-in</div>
        <div className="text-[13px] text-muted">
          Create a username and password to sign in with. Your access key then becomes an API key that you can rotate, and you can
          add passkeys and authenticator codes.
        </div>
        <AccountForm submitLabel="Create sign-in" onDone={reload} />
      </Card>
    );
  }

  return (
    <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
      <div className="px-4 py-3.5 font-bold">Sign-in</div>
      <Row>
        <span className="min-w-0 flex-1 truncate">
          <b>{account.username}</b> and password
        </span>
        <button type="button" className={linkButton} onClick={() => setEditing((v) => !v)}>
          {editing ? "Close" : "Change"}
        </button>
      </Row>
      {editing && (
        <div className="px-4 pb-3.5">
          <AccountForm
            username={account.username}
            submitLabel="Save"
            save={async (username, password) => {
              ask("Change your sign-in", async (current) => {
                await putAccount(username, password, current);
                setEditing(false);
                reload();
              });
            }}
            onDone={() => {}}
          >
            <span className="text-xs text-muted">Changing this signs out your other devices.</span>
          </AccountForm>
        </div>
      )}
      <Row>
        <span className="flex-1">
          Authenticator codes: <b>{account.totp ? "on" : "off"}</b>
          {account.totp && <span className="block text-[11px] text-muted">{account.recovery_codes_left} recovery codes left</span>}
        </span>
        {account.totp ? (
          <>
            <button
              type="button"
              className={linkButton}
              onClick={() => ask("Make new recovery codes", async (p) => {
                setRecovery((await newRecoveryCodes(p)).recovery_codes);
                reload();
              })}
            >
              New codes
            </button>
            <button type="button" className={linkButton} onClick={() => ask("Turn off authenticator codes", async (p) => {
              await disableTOTP(p);
              reload();
            })}>
              Turn off
            </button>
          </>
        ) : (
          <button type="button" className={linkButton} onClick={turnOn}>
            Turn on
          </button>
        )}
      </Row>
      {setup && (
        <form className="flex flex-col gap-3 border-t border-line px-4 py-3.5" onSubmit={(e) => void finishSetup(e)}>
          <span className="text-xs text-muted">Scan this with your authenticator app, then enter the code it shows.</span>
          <img className="size-44 self-center rounded-[10px] bg-white p-2" alt="QR code for your authenticator app" src={`data:image/svg+xml,${encodeURIComponent(renderSVG(setup.uri, { border: 1 }))}`} />
          <span className="break-all text-center font-mono text-xs">{setup.secret}</span>
          <Field label="Code" inputMode="numeric" autoComplete="one-time-code" value={code} onChange={(e) => setCode(e.target.value)} />
          <div className="flex gap-2">
            <button type="submit" className="btn primary" disabled={!code.trim()}>
              Turn on
            </button>
            <button type="button" className="btn" onClick={() => setSetup(null)}>
              Cancel
            </button>
          </div>
        </form>
      )}
      {recovery && (
        <Once
          title="Recovery codes"
          note="Each works once in place of an authenticator code. Keep them somewhere safe; they are not shown again."
          value={recovery.join("\n")}
          onDone={() => setRecovery(null)}
        />
      )}
      <Row>
        <span className="flex-1">
          Passkeys
          <span className="block text-[11px] text-muted">Sign in with your fingerprint, face or security key.</span>
        </span>
        {passkeysSupported() && (
          <button
            type="button"
            className={linkButton}
            onClick={() => ask("Add a passkey", async (p) => {
              await addPasskey(p, "");
              reload();
            })}
          >
            + Passkey
          </button>
        )}
      </Row>
      {!passkeysSupported() && (
        <div className="px-4 pb-3 text-xs text-muted">To add a passkey, open Jammy on a domain name over HTTPS, or on localhost.</div>
      )}
      {account.passkeys.map((p) => (
        <Row key={p.id}>
          <span className="min-w-0 flex-1">
            <b className="block truncate text-xs">{p.name}</b>
            <span className="text-[11px] text-muted">
              Added {day(p.created_at)} · used {ago(p.last_used_at)}
            </span>
          </span>
          <button type="button" className={`${linkButton} text-err`} onClick={() => ask(`Remove ${p.name}`, async (password) => {
            await removePasskey(p.id, password);
            reload();
          })}>
            Remove
          </button>
        </Row>
      ))}
    </Card>
  );
}

function KeysCard({ account, reload, ask, report }: CardProps) {
  const [adding, setAdding] = useState(false);
  const [name, setName] = useState("");
  const [scope, setScope] = useState<Scope>("read");
  const [days, setDays] = useState(90);
  const [made, setMade] = useState<APIKeyJSON | null>(null);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!name.trim()) return;
    ask("Create an API key", async (password) => {
      setMade(await createKey(name.trim(), scope, days, password));
      setAdding(false);
      setName("");
      reload();
    });
  };

  return (
    <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
      <div className="flex items-center justify-between gap-2 px-4 py-3.5">
        <span className="font-bold">API keys</span>
        <button type="button" className={linkButton} onClick={() => setAdding((v) => !v)}>
          {adding ? "Close" : "+ Key"}
        </button>
      </div>
      <div className="px-4 pb-3 text-xs text-muted">
        For scripts and other programs, sent as <code className="font-mono">Authorization: Bearer</code>. A key cannot change how
        you sign in.
      </div>
      {adding && (
        <form className="flex flex-col gap-3 px-4 pb-3.5" onSubmit={submit}>
          <Field label="Name" value={name} onChange={(e) => setName(e.target.value)} maxLength={64} required />
          <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
            Allowed to
            <select className={inputClass} value={scope} onChange={(e) => setScope(e.target.value as Scope)}>
              <option value="read">Read only: look, but change nothing</option>
              <option value="chat">Chat: read and send messages, no approvals or settings</option>
              <option value="full">Full access: everything except sign-in and keys</option>
            </select>
          </label>
          <label className="flex flex-col gap-1 text-xs font-semibold text-muted">
            Expires
            <select className={inputClass} value={days} onChange={(e) => setDays(Number(e.target.value))}>
              <option value={30}>In 30 days</option>
              <option value={90}>In 90 days</option>
              <option value={365}>In a year</option>
              <option value={0}>Never</option>
            </select>
          </label>
          <button type="submit" className="btn primary" disabled={!name.trim()}>
            Create key
          </button>
        </form>
      )}
      {made?.key && (
        <Once title={`Key for ${made.name}`} note="Copy it now; it is not shown again." value={made.key} onDone={() => setMade(null)} />
      )}
      {account.keys.map((k) => (
        <Row key={k.id} className="flex-wrap">
          <span className="min-w-0 flex-1">
            <b className="block truncate text-xs">
              {k.name} <span className="font-mono font-normal text-muted">{k.hint}</span>
            </b>
            <span className="block text-[11px] text-muted">
              {scopeLabels[k.scope]} · used {ago(k.last_used_at)}
              {k.expires_at > 0 && ` · expires ${day(k.expires_at)}`}
            </span>
          </span>
          <button type="button" className={linkButton} onClick={() => ask(`Rotate ${k.name}`, async (password) => {
            setMade(await rotateKey(k.id, password));
            reload();
          })}>
            Rotate
          </button>
          <button
            type="button"
            className={`${linkButton} text-err`}
            onClick={() => {
              if (window.confirm(`Revoke ${k.name}? Anything using it stops working.`)) revokeKey(k.id).then(reload, report);
            }}
          >
            Revoke
          </button>
        </Row>
      ))}
      {account.keys.length === 0 && <div className="px-4 pb-3 text-xs text-muted">No keys.</div>}
    </Card>
  );
}

function DevicesCard({ account, reload, report, logoutEverywhere }: CardProps & { logoutEverywhere: () => void }) {
  const signOut = (id: string, current: boolean) =>
    signOutDevice(id).then(() => {
      if (current) window.dispatchEvent(new Event("jammy:unauthorized"));
      else reload();
    }, report);

  return (
    <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
      <div className="px-4 py-3.5 font-bold">Signed-in devices</div>
      <div className="px-4 pb-3 text-xs text-muted">
        When Notifications is set up, you get an alert each time somewhere new signs in.
      </div>
      {account.devices.map((d) => (
        <Row key={d.id}>
          <span className="min-w-0 flex-1">
            <b className="block truncate text-xs">
              {d.name}
              {d.current && <span className="font-normal text-muted"> · this device</span>}
            </b>
            <span className="text-[11px] text-muted">
              Signed in {day(d.created_at)} with {d.method} · seen {ago(d.last_seen_at)}
            </span>
          </span>
          <button type="button" className={`${linkButton} text-err`} onClick={() => void signOut(d.id, d.current)}>
            Sign out
          </button>
        </Row>
      ))}
      <Row>
        <button
          type="button"
          className="btn w-full"
          onClick={() => {
            if (window.confirm("Sign out every browser and device, including this one?")) logoutEverywhere();
          }}
        >
          Log out everywhere
        </button>
      </Row>
    </Card>
  );
}

export function Security({ logoutEverywhere }: { logoutEverywhere: () => void }) {
  const [account, setAccount] = useState<AccountJSON | null>(null);
  const [asking, setAsking] = useState<Ask | null>(null);
  const [error, setError] = useState("");

  const report = useCallback((err: unknown) => setError(err instanceof ApiError ? err.message : "Something went wrong."), []);
  const reload = useCallback(() => {
    setError("");
    getAccount().then(setAccount, report);
  }, [report]);

  useEffect(() => {
    getAccount().then(setAccount, report);
  }, [report]);

  const ask = (title: string, run: Ask["run"]) => setAsking({ title, run });

  if (!account) return error ? <div className="basis-full text-xs text-err">{error}</div> : null;
  const props = { account, reload, ask, report };
  return (
    <>
      {error && (
        <div role="alert" className="basis-full text-xs text-err">
          {error}
        </div>
      )}
      <SignInCard {...props} />
      {account.account && <KeysCard {...props} />}
      <DevicesCard {...props} logoutEverywhere={logoutEverywhere} />
      {asking && <Confirm ask={asking} onClose={() => setAsking(null)} />}
    </>
  );
}
