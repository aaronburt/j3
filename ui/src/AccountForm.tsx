import { useState, type FormEvent, type ReactNode } from "react";
import { putAccount } from "./account";
import { ApiError } from "./api";
import { Field } from "./Field";

export const minPassword = 12;

type Props = {
  /** The access key, when it is already known; otherwise the form asks. */
  accessKey?: string;
  username?: string;
  submitLabel: string;
  onDone: () => void;
  /** Replaces the default save, to confirm a change some other way. */
  save?: (username: string, password: string) => Promise<void>;
  children?: ReactNode;
};

export function AccountForm({ accessKey, username: initial = "", submitLabel, onDone, save, children }: Props) {
  const [key, setKey] = useState(accessKey ?? "");
  const [username, setUsername] = useState(initial);
  const [password, setPassword] = useState("");
  const [again, setAgain] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (pending) return;
    if (password.length < minPassword) return setError(`Use at least ${minPassword} characters for the password.`);
    if (password !== again) return setError("The two passwords are not the same.");
    setPending(true);
    setError("");
    try {
      if (save) await save(username.trim(), password);
      else await putAccount(username.trim(), password, key.trim());
      setPassword("");
      setAgain("");
      onDone();
    } catch (err) {
      if (err instanceof ApiError) setError(err.message);
    } finally {
      setPending(false);
    }
  };

  return (
    <form className="account-form" onSubmit={(e) => void submit(e)}>
      {!save && accessKey === undefined && (
        <Field label="Access key (JAMMY_ACCESS_TOKEN)" type="password" value={key} onChange={(e) => setKey(e.target.value)} autoComplete="off" required />
      )}
      <Field label="Username" value={username} onChange={(e) => setUsername(e.target.value)} autoComplete="username" autoCapitalize="none" required />
      <Field label="New password" type="password" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="new-password" required />
      <Field label="Repeat the password" type="password" value={again} onChange={(e) => setAgain(e.target.value)} autoComplete="new-password" required />
      {error && (
        <p className="login-error" role="alert">
          {error}
        </p>
      )}
      <button className="btn primary" type="submit" disabled={pending}>
        {submitLabel}
      </button>
      {children}
    </form>
  );
}
