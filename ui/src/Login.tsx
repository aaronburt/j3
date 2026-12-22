import { useEffect, useState, type FormEvent } from "react";
import { AccountForm } from "./AccountForm";
import { ApiError, authMethods, login, passwordLogin } from "./api";
import { Jar } from "./icons";
import { passkeyLogin, passkeysSupported } from "./passkeys";

type Methods = { account: boolean; passkey: boolean };

export function Login({ onLogin }: { onLogin: () => void }) {
  const [methods, setMethods] = useState<Methods | null>(null);
  const [token, setToken] = useState("");
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [code, setCode] = useState("");
  const [needsCode, setNeedsCode] = useState(false);
  // Set after an access-key sign-in, to offer a username and password.
  const [setupKey, setSetupKey] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);

  useEffect(() => {
    document.body.classList.add("login-page");
    return () => document.body.classList.remove("login-page");
  }, []);

  useEffect(() => {
    authMethods().then(setMethods, () => setMethods({ account: false, passkey: false }));
  }, []);

  const attempt = async (action: () => Promise<void>) => {
    if (pending) return;
    setPending(true);
    setError("");
    try {
      await action();
    } catch (err) {
      if (err instanceof ApiError && err.codeRequired && !needsCode) {
        setNeedsCode(true);
      } else if (err instanceof Error) {
        setError(err.name === "NotAllowedError" ? "Passkey sign-in was cancelled." : err.message);
      } else {
        setError("login failed");
      }
    } finally {
      setPending(false);
    }
  };

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (methods?.account) {
      if (!username.trim() || !password) return;
      void attempt(async () => {
        await passwordLogin(username.trim(), password, code.trim());
        onLogin();
      });
      return;
    }
    const value = token.trim();
    if (!value) return;
    void attempt(async () => {
      await login(value);
      setSetupKey(value);
    });
  };

  const errorLine = error && (
    <p className="login-error" id="loginError" role="alert">
      {error}
    </p>
  );

  return (
    <>
      <div className="aura" aria-hidden="true">
        <i />
        <i />
      </div>
      <main className="login">
        <div className="login-jar">
          <Jar />
        </div>
        <h1 className="login-title">
          Hi, I'm <span className="grad-text">Jammy</span>.
        </h1>
        {setupKey !== null ? (
          <div className="login-card">
            <p className="login-lead">Choose a username and password to sign in with from now on.</p>
            <p className="login-note">Your access key keeps working as an API key.</p>
            <AccountForm accessKey={setupKey} submitLabel="Create sign-in" onDone={onLogin}>
              <button type="button" className="btn" onClick={onLogin}>
                Not now
              </button>
            </AccountForm>
          </div>
        ) : methods === null ? null : methods.account ? (
          <form className="login-card" onSubmit={submit}>
            <p className="login-lead">Sign in to pick up where you left off.</p>
            <div className="field">
              <label htmlFor="username">Username</label>
              <input
                id="username"
                type="text"
                autoFocus
                autoCapitalize="none"
                autoComplete="username"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
              />
            </div>
            <div className="field">
              <label htmlFor="password">Password</label>
              <input
                id="password"
                type="password"
                autoComplete="current-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                aria-describedby="loginError"
              />
            </div>
            {needsCode && (
              <div className="field">
                <label htmlFor="code">Code from your authenticator app</label>
                <input
                  id="code"
                  type="text"
                  autoFocus
                  autoCapitalize="none"
                  autoComplete="one-time-code"
                  value={code}
                  onChange={(e) => setCode(e.target.value)}
                />
                <p className="login-note">A recovery code works too.</p>
              </div>
            )}
            {errorLine}
            <button className="btn primary" type="submit" disabled={pending}>
              Sign in
            </button>
            {methods.passkey && passkeysSupported() && (
              <button
                type="button"
                className="btn"
                disabled={pending}
                onClick={() =>
                  void attempt(async () => {
                    await passkeyLogin();
                    onLogin();
                  })
                }
              >
                Sign in with a passkey
              </button>
            )}
          </form>
        ) : (
          <form className="login-card" onSubmit={submit}>
            <p className="login-lead">Enter your access token to pick up where you left off.</p>
            <div className="field">
              <label htmlFor="token">Access token</label>
              <input
                id="token"
                type="password"
                autoFocus
                value={token}
                onChange={(e) => setToken(e.target.value)}
                autoComplete="current-password"
                aria-describedby="loginError"
              />
            </div>
            {errorLine}
            <button className="btn primary" type="submit" disabled={pending}>
              Sign in
            </button>
          </form>
        )}
      </main>
    </>
  );
}
