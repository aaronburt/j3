import { useEffect, useState } from "react";
import { ApiError, login } from "./api";
import { Jar } from "./icons";

export function Login({ onLogin }: { onLogin: () => void }) {
  const [token, setToken] = useState("");
  const [error, setError] = useState("");
  const [pending, setPending] = useState(false);

  useEffect(() => {
    document.body.classList.add("login-page");
    return () => document.body.classList.remove("login-page");
  }, []);

  const submit = async () => {
    const value = token.trim();
    if (!value || pending) return;
    setPending(true);
    setError("");
    try {
      await login(value);
      onLogin();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "login failed");
    } finally {
      setPending(false);
    }
  };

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
        <form
          className="login-card"
          onSubmit={(e) => {
            e.preventDefault();
            void submit();
          }}
        >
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
          {error && (
            <p className="login-error" id="loginError" role="alert">
              {error}
            </p>
          )}
          <button className="btn primary" type="submit" disabled={pending}>
            Sign in
          </button>
        </form>
      </main>
    </>
  );
}
