import { useEffect, useRef, useState } from "react";
import {
  ApiError,
  deleteProvider,
  getSettings,
  getStatus,
  listProviderModels,
  listProviderPresets,
  putProvider,
  putSettings,
  type MediaConfig,
  type Policy,
  type ProviderJSON,
  type ProviderModelJSON,
  type ProviderPreset,
  type ProviderUpdate,
  type SettingsJSON,
  type StatusJSON,
} from "./api";
import { MCPCard } from "./MCPCard";
import { NotificationsCard } from "./NotificationsCard";
import { SecretsCard } from "./SecretsCard";
import { TimeZoneCard } from "./TimeZoneCard";
import { UpdatesCard } from "./UpdatesCard";
import { Security } from "./Security";
import { SSHCard } from "./SSHCard";
import { AllowedScriptsCard } from "./AllowedScriptsCard";
import { Card, IconButton, Pill, Row, Segmented, cx, inputClass } from "./ui";

export type Flavour = "strawberry" | "blueberry" | "apricot" | "kiwi";
export type ToolVisibility = "hidden" | "auto" | "always";

const toolVisibilityOptions: { value: ToolVisibility; label: string }[] = [
  { value: "hidden", label: "Minimise" },
  { value: "auto", label: "Auto" },
  { value: "always", label: "Always" },
];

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
  { name: "memory_move", fallback: "ask" },
  { name: "skill_save", fallback: "ask" },
  { name: "web_fetch", fallback: "ask" },
  { name: "web_screenshot", fallback: "ask" },
  { name: "browser_open", fallback: "ask" },
  { name: "browser_click", fallback: "ask" },
  { name: "browser_fill", fallback: "ask" },
  { name: "attach_file", fallback: "auto" },
  { name: "vision_analyze", fallback: "auto" },
  { name: "ocr_extract", fallback: "auto" },
  { name: "audio_transcribe", fallback: "auto" },
  { name: "audio_speak", fallback: "auto" },
  { name: "mcp_list_resources", fallback: "auto" },
  { name: "mcp_read_resource", fallback: "auto" },
  { name: "ssh_exec", fallback: "smart" },
  { name: "http_request", fallback: "ask" },
  { name: "app_save", fallback: "auto" },
  { name: "goal_create", fallback: "ask" },
  { name: "goal_update", fallback: "ask" },
  { name: "goal_progress", fallback: "auto" },
  { name: "show_card", fallback: "auto" },
  { name: "schedule_create", fallback: "ask" },
  { name: "schedule_delete", fallback: "ask" },
];

type Props = {
  flavour: Flavour;
  setFlavour: (f: Flavour) => void;
  dark: boolean;
  toggleDark: () => void;
  toolVisibility: ToolVisibility;
  setToolVisibility: (v: ToolVisibility) => void;
  logout: () => void;
  logoutEverywhere: () => void;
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

export function Settings({ flavour, setFlavour, dark, toggleDark, toolVisibility, setToolVisibility, logout, logoutEverywhere }: Props) {
  const [settings, setSettings] = useState<SettingsJSON | null>(null);
  const [presets, setPresets] = useState<ProviderPreset[]>([]);
  const [status, setStatus] = useState<StatusJSON | null>(null);
  const [loadError, setLoadError] = useState("");
  const [statusError, setStatusError] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [fallbacksDraft, setFallbacksDraft] = useState("");
  const [defaultProviderDraft, setDefaultProviderDraft] = useState("");
  const [defaultModelDraft, setDefaultModelDraft] = useState("");
  const [reasoningDraft, setReasoningDraft] = useState("");
  const [compactLimitDraft, setCompactLimitDraft] = useState("");
  const [classifierDraft, setClassifierDraft] = useState("");
  const [classifierReasoningDraft, setClassifierReasoningDraft] = useState("auto");
  const [mediaVisionDraft, setMediaVisionDraft] = useState("");
  const [mediaOCRDraft, setMediaOCRDraft] = useState("");
  const [mediaAudioInDraft, setMediaAudioInDraft] = useState("");
  const [mediaAudioInModeDraft, setMediaAudioInModeDraft] = useState<"transcription" | "chat_audio">("transcription");
  const [mediaAudioOutDraft, setMediaAudioOutDraft] = useState("");
  const [mediaAudioOutVoiceDraft, setMediaAudioOutVoiceDraft] = useState("");
  const [availableModels, setAvailableModels] = useState<Record<string, ProviderModelJSON[]>>({});
  const [modelsLoading, setModelsLoading] = useState(false);
  const [filterByModality, setFilterByModality] = useState(true);
  const [provName, setProvName] = useState("");
  const [provKey, setProvKey] = useState("");
  const [provBase, setProvBase] = useState("");
  const [provModels, setProvModels] = useState("");
  const settingsRef = useRef<SettingsJSON | null>(null);
  const queueRef = useRef<Promise<void>>(Promise.resolve());

  const loadModels = (providers: ProviderJSON[], refresh = false) => {
    const configured = providers.filter((p) => p.configured);
    if (configured.length === 0) return;
    setModelsLoading(true);
    void Promise.allSettled(
      configured.map(async (p) => ({ name: p.name, models: await listProviderModels(p.name, refresh) })),
    ).then((results) => {
      setAvailableModels((prev) => {
        const next = { ...prev };
        for (const r of results) {
          if (r.status === "fulfilled") {
            next[r.value.name] = r.value.models;
          }
        }
        return next;
      });
      setModelsLoading(false);
    });
  };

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
        setReasoningDraft(s.reasoning_effort || "auto");
        setCompactLimitDraft(s.compact_limit > 0 ? String(s.compact_limit) : "");
        setClassifierDraft(s.classifier_model ?? "");
        setClassifierReasoningDraft(s.classifier_reasoning || "auto");
        setMediaVisionDraft(s.media?.vision ?? "");
        setMediaOCRDraft(s.media?.ocr ?? "");
        setMediaAudioInDraft(s.media?.audio_in ?? "");
        setMediaAudioInModeDraft(s.media?.audio_in_mode === "chat_audio" ? "chat_audio" : "transcription");
        setMediaAudioOutDraft(s.media?.audio_out ?? "");
        setMediaAudioOutVoiceDraft(s.media?.audio_out_voice ?? "");
        loadModels(s.providers, false);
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
    listProviderPresets().then(
      (list) => {
        if (!cancel) setPresets(list);
      },
      () => {},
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
      <div className="flex min-h-0 flex-1 flex-wrap content-start gap-5 overflow-auto p-3 sm:p-4 md:p-6">
        <Card className="min-w-0 flex-1 basis-full px-4 py-3.5 text-muted sm:basis-[360px]">{loadError || "Loading settings…"}</Card>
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
  const presetLabels = new Map(presets.map((p) => [p.id, p.label]));
  const presetBaseURLs = new Map(presets.filter((p) => p.base_url).map((p) => [p.id, p.base_url ?? ""]));
  const presetDefaultBaseURLs = new Set(presetBaseURLs.values());
  const labelFor = (id: string) => presetLabels.get(id) ?? id;
  const providerNames = Array.from(new Set([...presets.map((p) => p.id), ...settings.providers.map((p) => p.name)]));
  const defaultProvider = settings.providers.find((p) => p.name === defaultProviderDraft);
  const mergedModelsFor = (provider: ProviderJSON | undefined) => {
    if (!provider) return [];
    const seen = new Set<string>();
    const out: string[] = [];
    for (const id of [...(provider.models ?? []), ...(availableModels[provider.name] ?? []).map((m) => m.id)]) {
      const trimmed = id.trim();
      if (!trimmed || seen.has(trimmed)) continue;
      seen.add(trimmed);
      out.push(trimmed);
    }
    return out;
  };
  const providerModels = mergedModelsFor(defaultProvider);
  const allProviderModelRefs = Array.from(
    new Set(settings.providers.flatMap((p) => mergedModelsFor(p).map((m) => `${p.name}/${m}`))),
  );
  const refsForModality = (direction: "input" | "output", modality: string) => {
    if (!filterByModality) return allProviderModelRefs;
    const out = new Set<string>();
    for (const p of settings.providers) {
      const meta = new Map((availableModels[p.name] ?? []).map((m) => [m.id, m]));
      for (const id of mergedModelsFor(p)) {
        const m = meta.get(id);
        const list = direction === "input" ? m?.input_modalities : m?.output_modalities;
        if (!list || list.length === 0 || list.includes(modality)) {
          out.add(`${p.name}/${id}`);
        }
      }
    }
    return Array.from(out);
  };
  const visionModelRefs = refsForModality("input", "image");
  const audioInModelRefs = refsForModality("input", "audio");
  const audioOutModelRefs = refsForModality("output", "audio");
  const totalDiscoveredModels = Object.values(availableModels).reduce((sum, list) => sum + list.length, 0);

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

  const saveReasoningEffort = () => {
    const draft = reasoningDraft;
    if (draft === settings.reasoning_effort) return;
    void mutate(
      () => putSettings({ reasoning_effort: draft }),
      (next) => setReasoningDraft((cur) => (cur === draft ? next.reasoning_effort : cur)),
      (prev) => setReasoningDraft((cur) => (cur === draft ? (prev?.reasoning_effort ?? cur) : cur)),
    );
  };

  const saveCompactLimit = () => {
    const draft = compactLimitDraft.trim();
    const value = draft === "" ? 0 : Number(draft);
    if (!Number.isInteger(value) || value < 0 || value > 10000000 || (value > 0 && value < 1024)) {
      setError("Compaction limit must be empty (auto) or between 1,024 and 10,000,000 tokens.");
      setCompactLimitDraft(settings.compact_limit > 0 ? String(settings.compact_limit) : "");
      return;
    }
    if (value === settings.compact_limit) return;
    void mutate(
      () => putSettings({ compact_limit: value }),
      (next) => setCompactLimitDraft((cur) => (cur === draft ? (next.compact_limit > 0 ? String(next.compact_limit) : "") : cur)),
      (prev) => setCompactLimitDraft((cur) => (cur === draft ? (prev && prev.compact_limit > 0 ? String(prev.compact_limit) : "") : cur)),
    );
  };

  const saveGoalLimit = (
    key: "goal_steps" | "goal_extend_steps" | "goal_max_extensions",
    raw: string,
    max: number,
    label: string,
  ) => {
    const value = Number(raw.trim());
    if (!Number.isInteger(value) || value < 1 || value > max) {
      setError(`${label} must be between 1 and ${max}.`);
      return;
    }
    if (value === settings[key]) return;
    void mutate(() => putSettings({ [key]: value }));
  };

  const saveHeartbeat = (raw: string) => {
    const value = raw.trim() === "" ? NaN : Number(raw);
    if (!Number.isInteger(value) || value < 0 || value > 1440) {
      setError("The heartbeat must be 0 (off) or between 1 and 1440 minutes.");
      return;
    }
    if (value === settings.heartbeat_minutes) return;
    void mutate(() => putSettings({ heartbeat_minutes: value }));
  };

  const saveClassifier = () => {
    const value = classifierDraft.trim();
    if (value === (settings.classifier_model ?? "")) return;
    void mutate(
      () => putSettings({ classifier_model: value }),
      (next) => setClassifierDraft((cur) => (cur === classifierDraft ? (next.classifier_model ?? "") : cur)),
      (prev) => setClassifierDraft((cur) => (cur === classifierDraft ? (prev?.classifier_model ?? "") : cur)),
    );
  };

  const saveClassifierReasoning = (draft: string) => {
    if (draft === (settings.classifier_reasoning || "auto")) return;
    void mutate(
      () => putSettings({ classifier_reasoning: draft }),
      (next) => setClassifierReasoningDraft((cur) => (cur === draft ? next.classifier_reasoning || "auto" : cur)),
      (prev) => setClassifierReasoningDraft((cur) => (cur === draft ? prev?.classifier_reasoning || "auto" : cur)),
    );
  };

  const saveMedia = (override?: Partial<MediaConfig>) => {
    const nextMedia: MediaConfig = {
      vision: (override?.vision ?? mediaVisionDraft).trim(),
      ocr: (override?.ocr ?? mediaOCRDraft).trim(),
      audio_in: (override?.audio_in ?? mediaAudioInDraft).trim(),
      audio_in_mode: (override?.audio_in_mode ?? mediaAudioInModeDraft) === "chat_audio" ? "chat_audio" : "transcription",
      audio_out: (override?.audio_out ?? mediaAudioOutDraft).trim(),
      audio_out_voice: (override?.audio_out_voice ?? mediaAudioOutVoiceDraft).trim(),
    };
    const cur = settings.media ?? {};
    if (
      nextMedia.vision === (cur.vision ?? "") &&
      nextMedia.ocr === (cur.ocr ?? "") &&
      nextMedia.audio_in === (cur.audio_in ?? "") &&
      nextMedia.audio_in_mode === (cur.audio_in_mode === "chat_audio" ? "chat_audio" : "transcription") &&
      nextMedia.audio_out === (cur.audio_out ?? "") &&
      nextMedia.audio_out_voice === (cur.audio_out_voice ?? "")
    ) {
      return;
    }
    void mutate(
      () => putSettings({ media: nextMedia }),
      (next) => {
        setMediaVisionDraft(next.media?.vision ?? "");
        setMediaOCRDraft(next.media?.ocr ?? "");
        setMediaAudioInDraft(next.media?.audio_in ?? "");
        setMediaAudioInModeDraft(next.media?.audio_in_mode === "chat_audio" ? "chat_audio" : "transcription");
        setMediaAudioOutDraft(next.media?.audio_out ?? "");
        setMediaAudioOutVoiceDraft(next.media?.audio_out_voice ?? "");
      },
      (prev) => {
        setMediaVisionDraft(prev?.media?.vision ?? "");
        setMediaOCRDraft(prev?.media?.ocr ?? "");
        setMediaAudioInDraft(prev?.media?.audio_in ?? "");
        setMediaAudioInModeDraft(prev?.media?.audio_in_mode === "chat_audio" ? "chat_audio" : "transcription");
        setMediaAudioOutDraft(prev?.media?.audio_out ?? "");
        setMediaAudioOutVoiceDraft(prev?.media?.audio_out_voice ?? "");
      },
    );
  };

  const saveProvider = async () => {
    const name = provName.trim();
    if (!name || busy) return;
    const body: ProviderUpdate = {};
    const key = provKey.trim();
    if (key) body.api_key = key;
    body.base_url = provBase.trim();
    body.models = Array.from(new Set(provModels.split(",").map((v) => v.trim()).filter(Boolean)));
    setBusy(true);
    const ok = await mutate(
      () => putProvider(name, body),
      (next) => {
        const saved = next.providers.find((p) => p.name === name);
        if (saved?.configured) loadModels([saved], true);
      },
    );
    setBusy(false);
    if (ok) setProvKey("");
  };

  const changeProviderName = (name: string) => {
    setProvName(name);
    const existing = settings.providers.find((p) => p.name === name);
    setProvModels((existing?.models ?? []).join(", "));
    const suggestedBase = existing?.base_url || presetBaseURLs.get(name);
    if (!suggestedBase) return;
    setProvBase((current) => {
      const trimmed = current.trim();
      if (trimmed === "" || presetDefaultBaseURLs.has(trimmed)) return suggestedBase;
      return current;
    });
  };

  const removeProvider = (name: string) => {
    if (busy) return;
    setBusy(true);
    void mutate(
      () => deleteProvider(name),
      (next, prev) => {
        setDefaultProviderDraft((cur) => (cur === prev?.default_provider ? next.default_provider : cur));
        setFallbacksDraft((cur) => (cur === (prev?.fallbacks.join(", ") ?? "") ? next.fallbacks.join(", ") : cur));
        setClassifierDraft((cur) => (cur === (prev?.classifier_model ?? "") ? (next.classifier_model ?? "") : cur));
        setMediaVisionDraft((cur) => (cur === (prev?.media?.vision ?? "") ? (next.media?.vision ?? "") : cur));
        setMediaOCRDraft((cur) => (cur === (prev?.media?.ocr ?? "") ? (next.media?.ocr ?? "") : cur));
        setMediaAudioInDraft((cur) => (cur === (prev?.media?.audio_in ?? "") ? (next.media?.audio_in ?? "") : cur));
        setMediaAudioOutDraft((cur) => (cur === (prev?.media?.audio_out ?? "") ? (next.media?.audio_out ?? "") : cur));
        setAvailableModels((cur) => {
          const copy = { ...cur };
          delete copy[name];
          return copy;
        });
      },
    ).finally(() => setBusy(false));
  };

  const setApproval = (tool: string, mode: Policy) => {
    void mutate(() => {
      const current = settingsRef.current?.approvals ?? {};
      return putSettings({ approvals: { ...current, [tool]: mode } });
    });
  };

  const toggleCustomIntroductions = () => {
    const next = !(settingsRef.current?.custom_introductions ?? false);
    void mutate(() => putSettings({ custom_introductions: next }));
  };

  return (
    <div className="flex min-h-0 flex-1 flex-wrap content-start gap-5 overflow-auto p-3 sm:p-4 md:p-6">
      {error && (
        <div role="alert" className="basis-full text-[13px] text-err">
          {error}
        </div>
      )}

      <UpdatesCard />

      <Card className="min-w-0 basis-full">
        <div className="px-4 py-3.5 font-bold">Appearance</div>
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
        <Row className="flex-wrap">
          <span className="flex-1 font-semibold">Flavour</span>
          <div role="group" aria-label="Flavour" className="inline-flex flex-none overflow-hidden rounded-[10px] border border-line">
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
        </Row>
        <Row>
          <span className="flex-1 font-semibold">This browser</span>
          <button type="button" className="pbtn" onClick={logout}>
            Log out
          </button>
        </Row>
      </Card>

      <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
        <div className="px-4 py-3.5 font-bold">Providers</div>
        {settings.providers.map((p) => (
          <Row key={p.name} className="flex-wrap">
            <span className="min-w-24 font-semibold">{p.name}</span>
            {p.name === settings.default_provider && <Pill>default</Pill>}
            <span className="font-mono text-xs text-muted">{p.key_hint || "no key"}</span>
            {p.models.length > 0 && (
              <span className="min-w-0 max-w-full truncate font-mono text-xs text-muted" title={p.models.join(", ")}>
                {p.models.join(", ")}
              </span>
            )}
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
            list="provider-names"
            value={provName}
            onChange={(e) => changeProviderName(e.target.value)}
            placeholder="Name"
            autoComplete="off"
            className={cx(inputClass, "font-mono")}
          />
          <datalist id="provider-names">
            {providerNames.map((name) => (
              <option key={name} value={name}>
                {labelFor(name)}
              </option>
            ))}
          </datalist>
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
            placeholder="Base URL (empty uses provider default)"
            autoComplete="off"
            className={cx(inputClass, "font-mono")}
          />
          <label htmlFor="prov-models" className="sr-only">
            Models
          </label>
          <input
            id="prov-models"
            value={provModels}
            onChange={(e) => setProvModels(e.target.value)}
            placeholder="Models (comma-separated)"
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
          <select
            id="def-prov"
            value={defaultProviderDraft}
            onChange={(e) => setDefaultProviderDraft(e.target.value)}
            onBlur={saveDefaultProvider}
            className={cx(inputClass, "font-mono")}
          >
            <option value="">Select a provider</option>
            {settings.providers.map((p) => (
              <option key={p.name} value={p.name}>
                {labelFor(p.name)}
              </option>
            ))}
            {defaultProviderDraft && !settings.providers.some((p) => p.name === defaultProviderDraft) && (
              <option value={defaultProviderDraft}>{labelFor(defaultProviderDraft)}</option>
            )}
          </select>
          <div className="flex items-center justify-between gap-2">
            <label htmlFor="def-model" className="text-[11px] font-bold uppercase tracking-wider text-muted">
              Default model
            </label>
            <button
              type="button"
              className="text-[11px] font-semibold text-muted hover:text-ink disabled:opacity-50"
              disabled={modelsLoading || !settings.providers.some((p) => p.configured)}
              onClick={() => loadModels(settings.providers, true)}
            >
              {modelsLoading ? "Loading models…" : `Refresh models${providerModels.length > 0 ? ` (${providerModels.length})` : ""}`}
            </button>
          </div>
          <input
            id="def-model"
            list="default-provider-models"
            value={defaultModelDraft}
            onChange={(e) => setDefaultModelDraft(e.target.value)}
            onBlur={saveDefaultModel}
            onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
            placeholder="Model"
            className={cx(inputClass, "font-mono")}
          />
          <datalist id="default-provider-models">
            {providerModels.map((model) => (
              <option key={model} value={model} />
            ))}
          </datalist>
          <label htmlFor="reasoning-effort" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            Reasoning effort
          </label>
          <select
            id="reasoning-effort"
            value={reasoningDraft}
            onChange={(e) => setReasoningDraft(e.target.value)}
            onBlur={saveReasoningEffort}
            className={cx(inputClass, "font-mono")}
          >
            <option value="auto">Auto</option>
            <option value="low">Low</option>
            <option value="medium">Medium</option>
            <option value="high">High</option>
          </select>
          <div className="text-xs text-muted">Auto lets the provider choose; or pick a level manually.</div>
          <label htmlFor="compact-limit" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            Compaction limit (tokens)
          </label>
          <input
            id="compact-limit"
            type="number"
            min={1024}
            max={10000000}
            step={1024}
            inputMode="numeric"
            value={compactLimitDraft}
            onChange={(e) => setCompactLimitDraft(e.target.value)}
            onBlur={saveCompactLimit}
            onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
            placeholder="Auto (75% of model context)"
            className={cx(inputClass, "font-mono")}
          />
          <div className="text-xs text-muted">
            Context window comes from the selected provider/model. Leave empty for 75% of it, or set a lower token limit. Values above the model window are capped.
          </div>
          <div className="text-[11px] font-bold uppercase tracking-wider text-muted">/goal limits</div>
          {(
            [
              ["goal_steps", "Initial step cap", 1000],
              ["goal_extend_steps", "Steps added per extension", 200],
              ["goal_max_extensions", "Maximum extensions", 100],
            ] as const
          ).map(([key, label, max]) => (
            <label key={key} className="flex items-center justify-between gap-3 text-sm">
              {label}
              <input
                type="number"
                min={1}
                max={max}
                defaultValue={settings[key]}
                key={`${key}-${settings[key]}`}
                onBlur={(e) => saveGoalLimit(key, e.target.value, max, label)}
                onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
                className={cx(inputClass, "w-28 font-mono")}
              />
            </label>
          ))}
          <div className="text-xs text-muted">
            A /goal run keeps working until the job is done. When it hits the step cap, the classifier decides whether to add more steps, up to the maximum number of extensions.
          </div>
          <label htmlFor="goal-reasoning" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            Goal reasoning
          </label>
          <select
            id="goal-reasoning"
            value={settings.goal_reasoning}
            onChange={(e) => {
              const value = e.target.value;
              void mutate(() => putSettings({ goal_reasoning: value }));
            }}
            className={cx(inputClass, "font-mono")}
          >
            <option value="highest">Highest the model offers</option>
            <option value="auto">Same as reasoning effort</option>
            <option value="low">Low</option>
            <option value="medium">Medium</option>
            <option value="high">High</option>
          </select>
          <div className="text-xs text-muted">How hard Jammy thinks when it works on your saved goals.</div>
          <div className="text-[11px] font-bold uppercase tracking-wider text-muted">Goal heartbeat</div>
          <label className="flex items-center justify-between gap-3 text-sm">
            Minutes between heartbeats
            <input
              type="number"
              min={0}
              max={1440}
              defaultValue={settings.heartbeat_minutes}
              key={`heartbeat-${settings.heartbeat_minutes}`}
              onBlur={(e) => saveHeartbeat(e.target.value)}
              onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
              className={cx(inputClass, "w-28 font-mono")}
            />
          </label>
          <div className="text-xs text-muted">
            How often Jammy looks for goals it can carry on with before their next check-in. The model runs only when there is one. 0 turns it off. The rules it follows are in HEARTBEAT.md, under Memory.
          </div>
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

      <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
        <div className="flex items-center justify-between gap-2 px-4 py-3.5">
          <span className="font-bold">Media models</span>
          <button
            type="button"
            className="text-[11px] font-semibold text-muted hover:text-ink disabled:opacity-50"
            disabled={modelsLoading || !settings.providers.some((p) => p.configured)}
            onClick={() => loadModels(settings.providers, true)}
          >
            {modelsLoading ? "Loading…" : totalDiscoveredModels > 0 ? `${totalDiscoveredModels} fetched · Refresh` : "Refresh"}
          </button>
        </div>
        <div className="flex flex-col gap-2.5 px-4 pb-4">
          <div className="text-xs text-muted">
            Assign specialist <span className="font-mono">provider/model</span> slots using any provider configured above (including custom OpenAI-compatible servers).
          </div>
          <label className="flex items-center gap-2 text-xs text-muted">
            <input
              type="checkbox"
              checked={filterByModality}
              onChange={(e) => setFilterByModality(e.target.checked)}
              className="accent-accent"
            />
            <span>Filter suggestions by matching modality (keeps models without metadata)</span>
          </label>
          <datalist id="media-vision-models">
            {visionModelRefs.map((ref) => (
              <option key={ref} value={ref} />
            ))}
          </datalist>
          <datalist id="media-audio-in-models">
            {audioInModelRefs.map((ref) => (
              <option key={ref} value={ref} />
            ))}
          </datalist>
          <datalist id="media-audio-out-models">
            {audioOutModelRefs.map((ref) => (
              <option key={ref} value={ref} />
            ))}
          </datalist>
          <label htmlFor="media-vision" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            Vision model (images &amp; screenshots)
          </label>
          <input
            id="media-vision"
            list="media-vision-models"
            value={mediaVisionDraft}
            onChange={(e) => setMediaVisionDraft(e.target.value)}
            onBlur={() => saveMedia()}
            onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
            placeholder="provider/model (e.g. openai/gpt-4o)"
            className={cx(inputClass, "font-mono")}
          />
          <label htmlFor="media-ocr" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            OCR model (PDFs &amp; scanned docs)
          </label>
          <input
            id="media-ocr"
            list="media-vision-models"
            value={mediaOCRDraft}
            onChange={(e) => setMediaOCRDraft(e.target.value)}
            onBlur={() => saveMedia()}
            onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
            placeholder="provider/model (e.g. mistral/mistral-ocr-latest)"
            className={cx(inputClass, "font-mono")}
          />
          <label htmlFor="media-audio-in" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            Audio input model (hearing / transcription)
          </label>
          <input
            id="media-audio-in"
            list="media-audio-in-models"
            value={mediaAudioInDraft}
            onChange={(e) => setMediaAudioInDraft(e.target.value)}
            onBlur={() => saveMedia()}
            onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
            placeholder="provider/model (e.g. openai/whisper-1)"
            className={cx(inputClass, "font-mono")}
          />
          <label htmlFor="media-audio-in-mode" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            Audio input mode
          </label>
          <select
            id="media-audio-in-mode"
            value={mediaAudioInModeDraft}
            onChange={(e) => {
              const mode = e.target.value === "chat_audio" ? "chat_audio" : "transcription";
              setMediaAudioInModeDraft(mode);
              saveMedia({ audio_in_mode: mode });
            }}
            className={cx(inputClass, "font-mono")}
          >
            <option value="transcription">Transcription endpoint (Whisper / STT)</option>
            <option value="chat_audio">Chat audio input (e.g. Gemini)</option>
          </select>
          <label htmlFor="media-audio-out" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            Audio output model (text-to-speech)
          </label>
          <input
            id="media-audio-out"
            list="media-audio-out-models"
            value={mediaAudioOutDraft}
            onChange={(e) => setMediaAudioOutDraft(e.target.value)}
            onBlur={() => saveMedia()}
            onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
            placeholder="provider/model (e.g. openai/tts-1)"
            className={cx(inputClass, "font-mono")}
          />
          <label htmlFor="media-audio-out-voice" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            Default voice (optional)
          </label>
          <input
            id="media-audio-out-voice"
            value={mediaAudioOutVoiceDraft}
            onChange={(e) => setMediaAudioOutVoiceDraft(e.target.value)}
            onBlur={() => saveMedia()}
            onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
            placeholder="e.g. alloy"
            className={cx(inputClass, "font-mono")}
          />
        </div>
      </Card>

      <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
        <div className="px-4 py-3.5 font-bold">Tool approvals</div>
        <div className="px-4 pb-2 text-xs text-muted">Smart checks safety rules, then asks a classifier whether the call matches your request; unsure calls ask you.</div>
        <div className="flex flex-col gap-2 px-4 pb-3">
          <label htmlFor="classifier-model" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            Classifier model (optional)
          </label>
          <datalist id="classifier-models">
            {allProviderModelRefs.map((ref) => (
              <option key={ref} value={ref} />
            ))}
          </datalist>
          <input
            id="classifier-model"
            list="classifier-models"
            value={classifierDraft}
            onChange={(e) => setClassifierDraft(e.target.value)}
            onBlur={saveClassifier}
            onKeyDown={(e) => e.key === "Enter" && e.currentTarget.blur()}
            placeholder="Empty = use the chat model"
            className={cx(inputClass, "font-mono")}
          />
          <div className="text-xs text-muted">
            A separate <span className="font-mono">provider/model</span> for Smart checks. A small, cheap model from another provider avoids sharing the chat model's blind spots.
          </div>
          <label htmlFor="classifier-reasoning" className="text-[11px] font-bold uppercase tracking-wider text-muted">
            Classifier reasoning
          </label>
          <select
            id="classifier-reasoning"
            value={classifierReasoningDraft}
            onChange={(e) => {
              setClassifierReasoningDraft(e.target.value);
              saveClassifierReasoning(e.target.value);
            }}
            className={cx(inputClass, "font-mono")}
          >
            <option value="auto">Auto</option>
            <option value="off">Off</option>
            <option value="low">Low</option>
            <option value="medium">Medium</option>
            <option value="high">High</option>
          </select>
          <div className="text-xs text-muted">
            How hard the classifier thinks for approval checks and /goal extensions. Mapped per provider; ignored for models that don't support reasoning.
          </div>
        </div>
        {tools.map((t) => (
          <Row key={t.name} className="flex-wrap">
            <span className="flex-1 font-mono">{t.name}</span>
            <Segmented
              label={`${t.name} policy`}
              value={t.policy}
              onChange={(p) => setApproval(t.name, p)}
              options={[
                { value: "auto", label: "Auto", icon: "auto" },
                { value: "smart", label: "Smart", icon: "smart" },
                { value: "ask", label: "Ask", icon: "ask" },
                { value: "deny", label: "Deny", icon: "deny" },
              ]}
            />
          </Row>
        ))}
      </Card>

      <AllowedScriptsCard />

      <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
        <div className="px-4 py-3.5 font-bold">Tool usage</div>
        <Row className="flex-wrap">
          <div className="flex min-w-0 flex-1 flex-col">
            <span className="font-semibold">Show tool calls</span>
            <span className="text-xs text-muted">
              Minimise hides them (approval prompts still show), Auto shows them while running and closes when done, Always keeps them expanded.
            </span>
          </div>
          <div role="group" aria-label="Tool usage visibility" className="inline-flex flex-none overflow-hidden rounded-[10px] border border-line">
            {toolVisibilityOptions.map((o) => (
              <button
                key={o.value}
                type="button"
                aria-pressed={toolVisibility === o.value}
                onClick={() => setToolVisibility(o.value)}
                className={cx(
                  "flex h-9 items-center border-0 px-3 text-xs font-semibold",
                  toolVisibility === o.value ? "bg-accent text-on" : "bg-transparent text-muted hover:text-fg",
                )}
              >
                {o.label}
              </button>
            ))}
          </div>
        </Row>
      </Card>

      <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
        <div className="px-4 py-3.5 font-bold">Custom introductions</div>
        <Row>
          <div className="flex min-w-0 flex-1 flex-col">
            <span className="font-semibold">AI welcome and suggestions</span>
            <span className="text-xs text-muted">Writes the welcome title and suggestions from your memory, chats, apps and goals, every few hours.</span>
          </div>
          <button
            type="button"
            role="switch"
            aria-checked={settings.custom_introductions}
            aria-label="Custom introductions"
            onClick={toggleCustomIntroductions}
            className={cx(
              "flex h-7 w-12 flex-none rounded-full p-[3px] transition-colors",
              settings.custom_introductions ? "justify-end bg-accent" : "bg-line",
            )}
          >
            <i className="block size-[22px] rounded-full bg-white" />
          </button>
        </Row>
      </Card>

      <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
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

      <MCPCard />

      <SSHCard />

      <SecretsCard />

      <NotificationsCard />

      <TimeZoneCard />

      <Security logoutEverywhere={logoutEverywhere} />

    </div>
  );
}
