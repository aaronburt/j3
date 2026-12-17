import { useEffect, useRef, useState } from "react";
import {
  ApiError,
  deleteProvider,
  getSettings,
  getStatus,
  putProvider,
  putSettings,
  type Policy,
  type ProviderUpdate,
  type SettingsJSON,
  type StatusJSON,
} from "./api";
import { Card, IconButton, Pill, Row, Segmented, cx, inputClass } from "./ui";

export type Flavour = "strawberry" | "blueberry" | "apricot" | "kiwi";

const flavours: { value: Flavour; hue: number }[] = [
  { value: "strawberry", hue: 5 },
  { value: "blueberry", hue: 285 },
  { value: "apricot", hue: 48 },
  { value: "kiwi", hue: 148 },
];

const fixedTools: { name: string; fallback: Policy }[] = [
  { name: "shell_exec", fallback: "auto" },
  { name: "file_write", fallback: "auto" },
  { name: "file_patch", fallback: "auto" },
  { name: "memory_append", fallback: "ask" },
  { name: "memory_replace", fallback: "ask" },
  { name: "skill_save", fallback: "ask" },
  { name: "web_fetch", fallback: "auto" },
];

type Props = {
  flavour: Flavour;
  setFlavour: (f: Flavour) => void;
  dark: boolean;
  toggleDark: () => void;
  logout: () => void;
};

function reason(err: unknown, fallback: string): string {
  return err instanceof ApiError ? err.message : fallback;
}

function probeDot(value: string): string {
  if (value === "ok") return "bg-ok";
  if (value === "not configured") return "bg-muted";
  return "bg-err";
}

function probeText(value: string): string | undefined {
  if (value === "ok") return undefined;
  if (value === "not configured") return "text-muted";
  return "text-err";
}

export function Settings({ flavour, setFlavour, dark, toggleDark, logout }: Props) {
  const [settings, setSettings] = useState<SettingsJSON | null>(null);
  const [status, setStatus] = useState<StatusJSON | null>(null);
  const [loadError, setLoadError] = useState("");
  const [statusError, setStatusError] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [fallbacksDraft, setFallbacksDraft] = useState("");
  const [defaultProviderDraft, setDefaultProviderDraft] = useState("");
  const [defaultModelDraft, setDefaultModelDraft] = useState("");
  const [provName, setProvName] = useState("");
  const [provKey, setProvKey] = useState("");
  const [provBase, setProvBase] = useState("");
  const settingsRef = useRef<SettingsJSON | null>(null);
  const queueRef = useRef<Promise<void>>(Promise.resolve());

  useEffect(() => {
    let cancel = false;
    getSettings().then(
      (s) => {
        if (cancel) return;
        settingsRef.current = s;
        setSettings(s);
        setFallbacksDraft(s.fallbacks.join(", "));
        setDefaultProviderDraft(s.default_provider);
        setDefaultModelDraft(s.default_model);
      },
      (err: unknown) => {
        if (!cancel) setLoadError(reason(err, "failed to load settings"));
      },
    );
    getStatus().then(
      (s) => {
        if (!cancel) setStatus(s);
      },
      (err: unknown) => {
        if (!cancel) setStatusError(reason(err, "failed to load status"));
      },
    );
    return () => {
      cancel = true;
    };
  }, []);

  const mutate = (
    call: () => Promise<SettingsJSON>,
    onSuccess?: (next: SettingsJSON, prev: SettingsJSON | null) => void,
    onError?: (prev: SettingsJSON | null) => void,
  ): Promise<boolean> => {
    const run = queueRef.current.then(async () => {
      const prev = settingsRef.current;
      setError("");
      try {
        const next = await call();
        settingsRef.current = next;
        setSettings(next);
        onSuccess?.(next, prev);
        return true;
      } catch (err) {
        setError(reason(err, "request failed"));
        onError?.(prev);
        return false;
      }
    });
    queueRef.current = run.then(() => undefined);
    return run;
  };

  if (!settings) {
    return (
      <div className="flex min-h-0 flex-1 flex-wrap content-start gap-5 overflow-auto p-4 md:p-6">
        <Card className="flex-1 basis-[360px] px-4 py-3.5 text-muted">{loadError || "Loading settings…"}</Card>
      </div>
    );
  }

  const tools: { name: string; policy: Policy }[] = [
    ...fixedTools.map((t) => ({ name: t.name, policy: settings.approvals[t.name] ?? t.fallback })),
    ...Object.entries(settings.approvals)
      .filter(([name]) => !fixedTools.some((t) => t.name === name))
      .sort(([a], [b]) => a.localeCompare(b))
      .map(([name, policy]) => ({ name, policy })),
  ];

  const saveFallbacks = () => {
    const draft = fallbacksDraft;
    const fallbacks = draft
      .split(",")
      .map((v) => v.trim())
      .filter(Boolean);
    if (fallbacks.length === settings.fallbacks.length && fallbacks.every((f, i) => f === settings.fallbacks[i])) return;
    void mutate(
      () => putSettings({ fallbacks }),
      (next) => setFallbacksDraft((cur) => (cur === draft ? next.fallbacks.join(", ") : cur)),
      (prev) => setFallbacksDraft((cur) => (cur === draft ? (prev?.fallbacks.join(", ") ?? cur) : cur)),
    );
  };

  const saveDefaultProvider = () => {
    const draft = defaultProviderDraft;
    const value = draft.trim();
    if (value === settings.default_provider) return;
    void mutate(
      () => putSettings({ default_provider: value }),
      (next) => setDefaultProviderDraft((cur) => (cur === draft ? next.default_provider : cur)),
      (prev) => setDefaultProviderDraft((cur) => (cur === draft ? (prev?.default_provider ?? cur) : cur)),
    );
  };

  const saveDefaultModel = () => {
    const draft = defaultModelDraft;
    const value = draft.trim();
    if (value === settings.default_model) return;
    void mutate(
      () => putSettings({ default_model: value }),
      (next) => setDefaultModelDraft((cur) => (cur === draft ? next.default_model : cur)),
      (prev) => setDefaultModelDraft((cur) => (cur === draft ? (prev?.default_model ?? cur) : cur)),
    );
  };

  const saveProvider = async () => {
    const name = provName.trim();
    if (!name || busy) return;
    const body: ProviderUpdate = {};
    const key = provKey.trim();
    if (key) body.api_key = key;
    const base = provBase.trim();
    if (base) body.base_url = base;
    setBusy(true);
    const ok = await mutate(() => putProvider(name, body));
    setBusy(false);
    if (ok) setProvKey("");
  };

  const removeProvider = (name: string) => {
    if (busy) return;
    setBusy(true);
    void mutate(
      () => deleteProvider(name),
      (next, prev) => {
        setDefaultProviderDraft((cur) => (cur === prev?.default_provider ? next.default_provider : cur));
        setFallbacksDraft((cur) => (cur === (prev?.fallbacks.join(", ") ?? "") ? next.fallbacks.join(", ") : cur));
      },
    ).finally(() => setBusy(false));
  };

  const setApproval = (tool: string, mode: Policy) => {
    void mutate(() => {
      const current = settingsRef.current?.approvals ?? {};
      return putSettings({ approvals: { ...current, [tool]: mode } });
    });
  };

  return (
    <div className="flex min-h-0 flex-1 flex-wrap content-start gap-5 overflow-auto p-4 md:p-6">
      {error && (
        <div role="alert" className="basis-full text-[13px] text-err">
          {error}
        </div>
      )}

      <Card className="flex-1 basis-[360px]">
        <div className="px-4 py-3.5 font-bold">Providers</div>
        {settings.providers.map((p) => (
          <Row key={p.name} className="flex-wrap">
            <span className="min-w-24 font-semibold">{p.name}</span>
            {p.name === settings.default_provider && <Pill>default</Pill>}
            <span className="font-mono text-xs text-muted">{p.key_hint || "no key"}</span>
            {p.base_url && <span className="hidden min-w-0 flex-1 truncate font-mono text-xs text-muted md:block">{p.base_url}</span>}
            <IconButton
              icon="trash"
              label={`Delete ${p.name}`}
              tone="danger"
              className="ml-auto"
              disabled={busy}
              onClick={() => removeProvider(p.name)}
            />
          </Row>
        ))}
        <form
          className="flex flex-col gap-2 border-t border-line px-4 py-3.5"
          onSubmit={(e) => {
            e.preventDefault();
            void saveProvider();
          }}
        >
          <div className="text-[11px] font-bold uppercase tracking-wider text-muted">Add / update provider</div>
          <label htmlFor="prov-name" className="sr-only">
            Provider name
          </label>
          <input
            id="prov-name"
            value={provName}
            onChange={(e) => setProvName(e.target.value)}
            placeholder="Name"
            autoComplete="off"
            className={cx(inputClass, "font-mono")}
          />
          <label htmlFor="prov-key" className="sr-only">
            API key
          </label>
          <input
            id="prov-key"
            type="password"
            value={provKey}
            onChange={(e) => setProvKey(e.target.value)}
            placeholder="API key"
            autoComplete="new-password"
            className={cx(inputClass, "font-mono")}
          />
          <label htmlFor="prov-base" className="sr-only">
            Base URL
          </label>
          <input
            id="prov-base"
            value={provBase}
            onChange={(e) => setProvBase(e.target.value)}
            placeholder="Base URL (optional)"
            autoComplete="off"
            className={cx(inputClass, "font-mono")}
          />
          <button
            type="submit"
            disabled={busy || !provName.trim()}
            className="flex h-10 items-center justify-center rounded-[10px] bg-accent font-semibold text-on disabled:opacity-50"
          >
            Save provider
          </button>
        </form>
        <div className="flex flex-col gap-2 border-t border-line px-4 py-3.5">
          <label htmlFor="def-prov" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            Default provider
          </label>
          <input
            id="def-prov"
            value={defaultProviderDraft}
            onChange={(e) => setDefaultProviderDraft(e.target.value)}
            onBlur={saveDefaultProvider}
            onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
            className={cx(inputClass, "font-mono")}
          />
          <label htmlFor="def-model" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            Default model
          </label>
          <input
            id="def-model"
            value={defaultModelDraft}
            onChange={(e) => setDefaultModelDraft(e.target.value)}
            onBlur={saveDefaultModel}
            onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
            className={cx(inputClass, "font-mono")}
          />
          <label htmlFor="fb" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            Fallback order
          </label>
          <input
            id="fb"
            value={fallbacksDraft}
            onChange={(e) => setFallbacksDraft(e.target.value)}
            onBlur={saveFallbacks}
            onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
            placeholder="provider/model, provider/model"
            className={cx(inputClass, "font-mono")}
          />
          <div className="text-xs text-muted">Comma-separated provider/model pairs.</div>
        </div>
      </Card>

      <Card className="flex-1 basis-[360px]">
        <div className="px-4 py-3.5 font-bold">Tool approvals</div>
        {tools.map((t) => (
          <Row key={t.name} className="flex-wrap">
            <span className="flex-1 font-mono">{t.name}</span>
            <Segmented
              label={`${t.name} policy`}
              value={t.policy}
              onChange={(p) => setApproval(t.name, p)}
              options={[
                { value: "auto", label: "Auto", icon: "auto" },
                { value: "ask", label: "Ask", icon: "ask" },
                { value: "deny", label: "Deny", icon: "deny" },
              ]}
            />
          </Row>
        ))}
      </Card>

      <Card className="flex-1 basis-[360px]">
        <div className="px-4 py-3.5 font-bold">Containers</div>
        {statusError && <div className="px-4 pb-3.5 text-[13px] text-err">{statusError}</div>}
        {status ? (
          <>
            <Row>
              <span className={cx("size-2 rounded-full", status.core === "ok" ? "bg-ok" : "bg-err")} />
              <span className="min-w-32 font-mono font-semibold">jammy-core</span>
              <span className="hidden flex-1 text-[13px] text-muted sm:block">control plane</span>
              <span className="ml-auto font-mono text-xs sm:ml-0">{status.core || "unknown"}</span>
            </Row>
            <Row>
              <span className={cx("size-2 rounded-full", status.workspace?.status === "ok" ? "bg-ok" : "bg-err")} />
              <span className="min-w-32 font-mono font-semibold">jammy-workspace</span>
              <span className="hidden flex-1 text-[13px] text-muted sm:block">sandbox</span>
              <span
                className={cx(
                  "ml-auto max-w-[60%] break-words text-right font-mono text-xs sm:ml-0",
                  status.workspace?.status !== "ok" && "text-err",
                )}
              >
                {status.workspace ? status.workspace.status || "unknown" : status.workspace_error || "unavailable"}
              </span>
            </Row>
            <Row>
              <span className={cx("size-2 rounded-full", probeDot(status.search))} />
              <span className="min-w-32 font-mono font-semibold">jammy-search</span>
              <span className="hidden flex-1 text-[13px] text-muted sm:block">web search</span>
              <span
                className={cx(
                  "ml-auto max-w-[60%] break-words text-right font-mono text-xs sm:ml-0",
                  probeText(status.search),
                )}
              >
                {status.search || "unknown"}
              </span>
            </Row>
            <Row>
              <span className={cx("size-2 rounded-full", probeDot(status.browser))} />
              <span className="min-w-32 font-mono font-semibold">jammy-browser</span>
              <span className="hidden flex-1 text-[13px] text-muted sm:block">headless browser</span>
              <span
                className={cx(
                  "ml-auto max-w-[60%] break-words text-right font-mono text-xs sm:ml-0",
                  probeText(status.browser),
                )}
              >
                {status.browser || "unknown"}
              </span>
            </Row>
          </>
        ) : (
          !statusError && <div className="px-4 pb-3.5 text-[13px] text-muted">Checking status…</div>
        )}
      </Card>

      <Card className="flex flex-1 basis-[360px] flex-col gap-2.5 p-4">
        <div className="font-bold">Access</div>
        <div className="text-[13px] text-muted">One user, one token. Session cookie is HttpOnly and SameSite=Strict.</div>
        <label htmlFor="tok" className="text-[11px] font-bold uppercase tracking-wider text-muted">
          Access token
        </label>
        <input id="tok" type="password" readOnly value="••••••••••••••••" className={cx(inputClass, "font-mono")} />
        <div className="text-[11px] font-bold uppercase tracking-wider text-muted">Flavour</div>
        <div role="group" aria-label="Flavour" className="inline-flex self-start overflow-hidden rounded-[10px] border border-line">
          {flavours.map((f) => (
            <button
              key={f.value}
              type="button"
              aria-label={f.value}
              title={f.value}
              aria-pressed={flavour === f.value}
              onClick={() => setFlavour(f.value)}
              className={cx("flex h-10 w-12 items-center justify-center border-0", flavour === f.value ? "bg-soft" : "bg-transparent")}
            >
              <span className="block size-4 rounded-full" style={{ background: `oklch(0.6 0.2 ${f.hue})` }} />
            </button>
          ))}
        </div>
      </Card>

      <Card className="basis-full md:hidden">
        <div className="px-4 py-3.5 font-bold">Account</div>
        <Row>
          <span className="flex-1 font-semibold">Dark mode</span>
          <button
            type="button"
            role="switch"
            aria-checked={dark}
            aria-label="Dark mode"
            onClick={toggleDark}
            className={cx("flex h-7 w-12 rounded-full p-[3px]", dark ? "justify-end bg-accent" : "bg-line")}
          >
            <i className="block size-[22px] rounded-full bg-white" />
          </button>
        </Row>
        <Row>
          <IconButton icon="logout" label="Log out" tone="danger" size={44} wide className="w-full" onClick={logout} />
        </Row>
      </Card>
    </div>
  );
}
