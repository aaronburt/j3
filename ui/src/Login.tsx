import { useState } from "react";
import { Icon, Logo } from "./icons";
import { cx, inputClass } from "./ui";

export function Login({ onLogin }: { onLogin: () => void }) {
  const [token, setToken] = useState("");
  return (
    <div className="flex h-full items-center justify-center p-4">
      <form
        className="flex w-full max-w-sm flex-col gap-3 rounded-2xl border border-line bg-surface p-6"
        onSubmit={(e) => {
          e.preventDefault();
          if (token.trim()) onLogin();
        }}
      >
        <div className="flex items-center gap-2.5">
          <Logo size={40} />
          <h1 className="text-xl font-bold">Jammy</h1>
        </div>
        <label htmlFor="token" className="text-[11px] font-bold uppercase tracking-wider text-muted">
          Access token
        </label>
        <input
          id="token"
          type="password"
          autoFocus
          value={token}
          onChange={(e) => setToken(e.target.value)}
          className={cx(inputClass, "font-mono")}
        />
        <button
          type="submit"
          aria-label="Log in"
          title="Log in"
          className="flex h-11 items-center justify-center rounded-[10px] bg-accent font-semibold text-on"
        >
          <Icon name="logout" />
        </button>
      </form>
    </div>
  );
}
