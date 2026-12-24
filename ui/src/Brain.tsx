import { useEffect, useRef, useState } from "react";
import {
  deleteSkill,
  getHeartbeat,
  getMemory,
  getSkill,
  getSoul,
  listSkills,
  updateHeartbeat,
  updateMemory,
  updateSkill,
  updateSoul,
  type Skill,
} from "./api";
import { Card, IconButton, Pill, Row, cx, inputClass } from "./ui";

const LIMIT = 8192;
const SKILL_NAME = /^[a-z0-9][a-z0-9-]{0,63}$/;

type Editor = { original: string | null; name: string; description: string; body: string };

function errorText(err: unknown): string {
  return err instanceof Error ? err.message : String(err);
}

export function Brain() {
  const [soul, setSoul] = useState("");
  const [heartbeat, setHeartbeat] = useState("");
  const [mem, setMem] = useState("");
  const [cap, setCap] = useState(LIMIT);
  const [skills, setSkills] = useState<Skill[]>([]);
  const [editor, setEditor] = useState<Editor | null>(null);
  const [saved, setSaved] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const savedTimer = useRef<number | undefined>(undefined);
  const editorToken = useRef(0);

  useEffect(() => {
    let cancel = false;
    Promise.all([getSoul(), getHeartbeat(), getMemory(), listSkills()]).then(
      ([soulDoc, heartbeatDoc, memDoc, skillList]) => {
        if (cancel) return;
        setSoul(soulDoc.content);
        setHeartbeat(heartbeatDoc.content);
        setMem(memDoc.content);
        setCap(memDoc.cap || LIMIT);
        setSkills(skillList);
      },
      (err: unknown) => {
        if (!cancel) setError(errorText(err));
      },
    );
    return () => {
      cancel = true;
    };
  }, []);

  useEffect(() => () => window.clearTimeout(savedTimer.current), []);

  const flashSaved = (key: string) => {
    setSaved(key);
    window.clearTimeout(savedTimer.current);
    savedTimer.current = window.setTimeout(() => setSaved(""), 1800);
  };

  const saveSoul = () => {
    setError("");
    void updateSoul(soul).then(
      () => flashSaved("soul"),
      (err: unknown) => setError(errorText(err)),
    );
  };

  const saveHeartbeat = () => {
    setError("");
    void updateHeartbeat(heartbeat).then(
      () => flashSaved("heartbeat"),
      (err: unknown) => setError(errorText(err)),
    );
  };

  const saveMemory = () => {
    setError("");
    void updateMemory(mem).then(
      () => flashSaved("memory"),
      (err: unknown) => setError(errorText(err)),
    );
  };

  const editSkill = (name: string) => {
    setError("");
    const token = ++editorToken.current;
    setBusy(false);
    void getSkill(name).then(
      (detail) => {
        if (editorToken.current !== token) return;
        setEditor({ original: name, name: detail.name, description: detail.description, body: detail.body });
      },
      (err: unknown) => {
        if (editorToken.current !== token) return;
        setError(errorText(err));
      },
    );
  };

  const newSkill = () => {
    editorToken.current++;
    setBusy(false);
    setError("");
    setEditor({ original: null, name: "", description: "", body: "" });
  };

  const closeEditor = () => {
    editorToken.current++;
    setBusy(false);
    setEditor(null);
  };

  const saveEditor = () => {
    if (!editor || busy) return;
    if (!SKILL_NAME.test(editor.name)) {
      setError("Skill name must be lowercase letters, digits or hyphens, starting with a letter or digit, up to 64 characters.");
      return;
    }
    setError("");
    const token = editorToken.current;
    const name = editor.name;
    const description = editor.description;
    const body = editor.body;
    setBusy(true);
    void updateSkill(name, description, body).then(
      () => {
        const entry: Skill = { name, description };
        setSkills((prev) => {
          const exists = prev.some((k) => k.name === name);
          const next = exists ? prev.map((k) => (k.name === name ? entry : k)) : [...prev, entry];
          return next.sort((a, b) => a.name.localeCompare(b.name));
        });
        if (editorToken.current !== token) return;
        setBusy(false);
        setEditor((cur) => (cur ? { ...cur, original: name, name } : cur));
        flashSaved(`skill:${name}`);
      },
      (err: unknown) => {
        if (editorToken.current !== token) return;
        setBusy(false);
        setError(errorText(err));
      },
    );
  };

  const deleteEditor = () => {
    if (!editor || busy) return;
    setError("");
    if (editor.original === null) {
      closeEditor();
      return;
    }
    const token = editorToken.current;
    const name = editor.original;
    setBusy(true);
    void deleteSkill(name).then(
      () => {
        setSkills((prev) => prev.filter((k) => k.name !== name));
        if (editorToken.current !== token) return;
        setBusy(false);
        setEditor(null);
      },
      (err: unknown) => {
        if (editorToken.current !== token) return;
        setBusy(false);
        setError(errorText(err));
      },
    );
  };

  const skillEditor = (ed: Editor) => (
    <div key={ed.original ?? "new"} className="flex flex-col gap-2.5 border-t border-line px-4 py-3.5">
      <div className="flex flex-wrap items-center gap-2.5">
        {ed.original === null ? (
          <input
            aria-label="Skill name"
            placeholder="skill-name"
            value={ed.name}
            disabled={busy}
            onChange={(e) => setEditor({ ...ed, name: e.target.value })}
            className={cx(inputClass, "min-w-36 flex-1 font-mono")}
          />
        ) : (
          <span className="min-w-36 font-mono font-semibold">{ed.name}</span>
        )}
        {saved === `skill:${ed.name}` && <Pill>Saved</Pill>}
      </div>
      <input
        aria-label="Description"
        placeholder="Description"
        value={ed.description}
        disabled={busy}
        onChange={(e) => setEditor({ ...ed, description: e.target.value })}
        className={inputClass}
      />
      <textarea
        aria-label="Skill body"
        rows={8}
        value={ed.body}
        disabled={busy}
        onChange={(e) => setEditor({ ...ed, body: e.target.value })}
        className={cx(inputClass, "font-mono")}
      />
      {error && <div className="text-[13px] text-err">{error}</div>}
      <div className="flex items-center gap-2">
        <IconButton icon="save" label="Save skill" tone="primary" disabled={busy} onClick={saveEditor} />
        <IconButton icon="trash" label="Delete skill" tone="danger" disabled={busy} onClick={deleteEditor} />
        <IconButton icon="x" label="Cancel" disabled={busy} onClick={closeEditor} />
      </div>
    </div>
  );

  const bytes = new TextEncoder().encode(mem).length;
  const pct = Math.min(100, Math.round((bytes / cap) * 100));
  const over = bytes > cap;
  const near = bytes > cap * 0.8;
  const tone = over ? "text-err" : near ? "text-warn" : "text-ok";
  const bar = over ? "bg-err" : near ? "bg-warn" : "bg-ok";

  return (
    <div className="flex min-h-0 flex-1 flex-wrap content-start gap-5 overflow-auto p-3 sm:p-4 md:p-6">
      {error && !editor && <div className="basis-full text-[13px] text-err">{error}</div>}
      <Card className="flex min-w-0 flex-1 basis-full flex-col gap-2.5 p-4 sm:basis-[340px]">
        <div className="flex flex-wrap items-center gap-2.5">
          <div className="font-bold">SOUL.md</div>
          <Pill>read-only to the agent</Pill>
        </div>
        <div className="text-[13px] text-muted">Default persona. Only you can edit this.</div>
        <textarea aria-label="SOUL.md" rows={10} value={soul} onChange={(e) => setSoul(e.target.value)} className={cx(inputClass, "font-mono")} />
        <div className="flex items-center gap-2.5">
          <IconButton icon="save" label="Save" tone="primary" onClick={saveSoul} />
          {saved === "soul" && <Pill>Saved</Pill>}
        </div>
      </Card>
      <Card className="flex min-w-0 flex-1 basis-full flex-col gap-2.5 p-4 sm:basis-[340px]">
        <div className="flex flex-wrap items-center gap-2.5">
          <div className="font-bold">HEARTBEAT.md</div>
          <Pill>read-only to the agent</Pill>
        </div>
        <div className="text-[13px] text-muted">The rules Jammy follows when it plans and works on your goals, and when it asks you something. Only you can edit this.</div>
        <textarea aria-label="HEARTBEAT.md" rows={10} value={heartbeat} onChange={(e) => setHeartbeat(e.target.value)} className={cx(inputClass, "font-mono")} />
        <div className="flex items-center gap-2.5">
          <IconButton icon="save" label="Save" tone="primary" onClick={saveHeartbeat} />
          {saved === "heartbeat" && <Pill>Saved</Pill>}
        </div>
      </Card>
      <Card className="flex min-w-0 flex-1 basis-full flex-col gap-2.5 p-4 sm:basis-[340px]">
        <div className="flex flex-wrap items-center gap-2.5">
          <div className="font-bold">MEMORY.md</div>
          <Pill className={cx("ml-auto bg-line", tone)}>{(bytes / 1024).toFixed(1)} KB of {cap / 1024} KB</Pill>
        </div>
        <div className="h-2 overflow-hidden rounded-full bg-line">
          <div className={cx("h-full", bar)} style={{ width: `${pct}%` }} />
        </div>
        <div className={cx("text-[13px]", tone)}>
          {over ? "Over the soft cap. The agent will be asked to consolidate." : near ? "Close to the 8 KB cap." : "Plenty of room."}
        </div>
        <textarea aria-label="MEMORY.md" rows={10} value={mem} onChange={(e) => setMem(e.target.value)} className={cx(inputClass, "font-mono")} />
        <div className="flex items-center gap-2.5">
          <IconButton icon="save" label="Save" tone="primary" onClick={saveMemory} />
          {saved === "memory" && <Pill>Saved</Pill>}
        </div>
      </Card>
      <Card className="basis-full">
        <div className="flex flex-wrap items-center gap-x-2.5 px-4 py-3.5">
          <div className="font-bold">Skills</div>
          <span className="text-[13px] text-muted">Only the index is in the prompt; full text loads on demand.</span>
          <IconButton icon="plus" label="New skill" className="ml-auto" disabled={busy} onClick={newSkill} />
        </div>
        {skills.map((k) =>
          editor && editor.original === k.name ? (
            skillEditor(editor)
          ) : (
            <Row key={k.name}>
              <span className="min-w-36 font-mono font-semibold">{k.name}</span>
              <span className="hidden flex-1 text-muted sm:block">{k.description}</span>
              <IconButton icon="edit" label={`Edit ${k.name}`} className="ml-auto sm:ml-0" disabled={busy} onClick={() => editSkill(k.name)} />
            </Row>
          ),
        )}
        {editor && editor.original === null && skillEditor(editor)}
      </Card>
    </div>
  );
}
