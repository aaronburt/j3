import { useEffect, useRef, useState, type ReactNode } from "react";
import { Icon } from "./icons";
import { request } from "./api";

const keywordSets: Record<string, Set<string>> = {
  default: new Set([
    "const", "let", "var", "function", "return", "if", "else", "for", "while", "class", "import", "from", "export", "async", "await",
    "def", "try", "except", "finally", "with", "as", "in", "not", "and", "or", "lambda", "pass", "break", "continue", "yield",
    "package", "func", "type", "struct", "interface", "map", "chan", "go", "defer", "range", "select", "switch", "case", "default",
    "true", "false", "null", "nil", "None", "True", "False", "new", "this", "throw", "catch", "extends", "implements", "public", "private",
  ]),
  shell: new Set(["if", "then", "else", "fi", "for", "do", "done", "while", "case", "esac", "function", "export", "local", "echo", "cd", "pwd", "exit", "return"]),
};

function tokenize(code: string, lang: string): ReactNode[] {
  const language = lang.toLowerCase();
  const keywords = language === "bash" || language === "sh" || language === "shell" ? keywordSets.shell : keywordSets.default;
  const hashComments = ["python", "py", "bash", "sh", "shell", "yaml", "yml"].includes(language);
  const out: ReactNode[] = [];
  let plain = "";
  let i = 0;
  let key = 0;
  const push = (text: string, cls?: string) => {
    if (text === "") return;
    if (!cls) {
      plain += text;
      return;
    }
    if (plain) {
      out.push(plain);
      plain = "";
    }
    out.push(
      <span key={key++} className={cls}>
        {text}
      </span>,
    );
  };
  while (i < code.length) {
    const rest = code.slice(i);
    const ch = code[i];
    if (ch === "\n") {
      push(ch);
      i++;
      continue;
    }
    if (ch === "/" && code[i + 1] === "/" && !hashComments) {
      let end = code.indexOf("\n", i);
      if (end < 0) end = code.length;
      push(code.slice(i, end), "hljs-comment");
      i = end;
      continue;
    }
    if (ch === "/" && code[i + 1] === "*") {
      let end = code.indexOf("*/", i + 2);
      end = end < 0 ? code.length : end + 2;
      push(code.slice(i, end), "hljs-comment");
      i = end;
      continue;
    }
    if (ch === "#" && hashComments) {
      let end = code.indexOf("\n", i);
      if (end < 0) end = code.length;
      push(code.slice(i, end), "hljs-comment");
      i = end;
      continue;
    }
    if (ch === '"' || ch === "'" || ch === "`") {
      let j = i + 1;
      while (j < code.length) {
        if (code[j] === "\\") {
          j += 2;
          continue;
        }
        if (code[j] === ch) {
          j++;
          break;
        }
        j++;
      }
      push(code.slice(i, j), "hljs-string");
      i = j;
      continue;
    }
    if (/[0-9]/.test(ch) && (i === 0 || !/[A-Za-z0-9_]/.test(code[i - 1]))) {
      const m = /^[0-9][0-9._a-fA-FxX]*/.exec(rest);
      if (m) {
        push(m[0], "hljs-number");
        i += m[0].length;
        continue;
      }
    }
    if (/[A-Za-z_$]/.test(ch)) {
      const m = /^[A-Za-z_$][A-Za-z0-9_$]*/.exec(rest);
      if (m) {
        if (keywords.has(m[0])) push(m[0], "hljs-keyword");
        else if (m[0] === "true" || m[0] === "false" || m[0] === "null" || m[0] === "nil" || m[0] === "None") push(m[0], "hljs-literal");
        else push(m[0]);
        i += m[0].length;
        continue;
      }
    }
    push(ch);
    i++;
  }
  if (plain) out.push(plain);
  return out;
}

async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
  }
  try {
    const area = document.createElement("textarea");
    area.value = text;
    area.setAttribute("readonly", "");
    area.style.position = "fixed";
    area.style.top = "0";
    area.style.left = "-9999px";
    area.style.opacity = "0";
    document.body.appendChild(area);
    area.focus();
    area.select();
    area.setSelectionRange(0, text.length);
    try {
      return document.execCommand("copy");
    } finally {
      area.remove();
    }
  } catch {
    return false;
  }
}

export function useCopyFeedback() {
  const [state, setState] = useState<"idle" | "copied" | "failed">("idle");
  const timer = useRef<number | null>(null);
  useEffect(() => {
    return () => {
      if (timer.current !== null) window.clearTimeout(timer.current);
    };
  }, []);
  const copy = async (text: string) => {
    if (timer.current !== null) window.clearTimeout(timer.current);
    const ok = await copyText(text);
    setState(ok ? "copied" : "failed");
    timer.current = window.setTimeout(() => setState("idle"), 1600);
    return ok;
  };
  const label = state === "copied" ? "Copied" : state === "failed" ? "Copy failed" : "Copy";
  return { label, copy };
}

const runnableLangs = new Set(["python", "py", "python3", "bash", "sh", "shell"]);

type RunResult = { output: string; exit_code: number; truncated?: boolean; error?: string };

function CodeBlock({ code, lang }: { code: string; lang: string }) {
  const { label, copy } = useCopyFeedback();
  const [running, setRunning] = useState(false);
  const [result, setResult] = useState<RunResult | { failure: string } | null>(null);
  const runnable = runnableLangs.has(lang.toLowerCase());
  const run = async () => {
    setRunning(true);
    setResult(null);
    try {
      setResult(await request<RunResult>("POST", "/api/run", { lang, code }));
    } catch (err) {
      setResult({ failure: err instanceof Error ? err.message : "run failed" });
    } finally {
      setRunning(false);
    }
  };
  return (
    <div className="codeblock">
      <div className="bar">
        <i />
        <i />
        <span className="file">{lang || "code"}</span>
        {runnable && (
          <button type="button" className="run" disabled={running} onClick={() => void run()} title="Run in the workspace">
            {running ? "Running…" : "Run"}
          </button>
        )}
        <button type="button" onClick={() => void copy(code)}>
          {label}
        </button>
      </div>
      <pre><code>{lang ? tokenize(code, lang) : code}</code></pre>
      {result && (
        <pre className="run-output" aria-label="Run output">
          <code>
            {"failure" in result
              ? `error: ${result.failure}`
              : `${result.output}${result.error ? `\n[${result.error}]` : `\n[exit ${result.exit_code}]`}${result.truncated ? "\n[output truncated]" : ""}`}
          </code>
        </pre>
      )}
    </div>
  );
}

const inlinePattern = /(`[^`\n]+`|\*\*[^*\n]+\*\*|(?<![A-Za-z0-9_])__[^_\n]+__(?![A-Za-z0-9_])|~~[^~\n]+~~|\*[^*\n]+\*|(?<![A-Za-z0-9_])_[^_\n]+_(?![A-Za-z0-9_])|\[[^\]\n]+\]\([^)\s]+\))/g;

function safeHref(url: string): boolean {
  return /^(https?:|mailto:)/i.test(url);
}

function renderInline(text: string, keyPrefix: string): ReactNode[] {
  const out: ReactNode[] = [];
  let last = 0;
  let index = 0;
  for (const match of text.matchAll(inlinePattern)) {
    const start = match.index ?? 0;
    if (start > last) out.push(text.slice(last, start));
    const token = match[0];
    const key = `${keyPrefix}-${index++}`;
    if (token.startsWith("`") && token.endsWith("`")) {
      out.push(<code key={key}>{token.slice(1, -1)}</code>);
    } else if ((token.startsWith("**") && token.endsWith("**")) || (token.startsWith("__") && token.endsWith("__"))) {
      out.push(<strong key={key}>{renderInline(token.slice(2, -2), key)}</strong>);
    } else if (token.startsWith("~~") && token.endsWith("~~")) {
      out.push(<del key={key}>{renderInline(token.slice(2, -2), key)}</del>);
    } else if (token.startsWith("*") && token.endsWith("*")) {
      out.push(<em key={key}>{renderInline(token.slice(1, -1), key)}</em>);
    } else if (token.startsWith("_") && token.endsWith("_")) {
      out.push(<em key={key}>{renderInline(token.slice(1, -1), key)}</em>);
    } else if (token.startsWith("[")) {
      const close = token.indexOf("](");
      const label = token.slice(1, close);
      const href = token.slice(close + 2, -1);
      if (safeHref(href)) {
        out.push(
          <a key={key} href={href} target="_blank" rel="noreferrer noopener">
            {renderInline(label, key)}
          </a>,
        );
      } else {
        out.push(token);
      }
    } else {
      out.push(token);
    }
    last = start + token.length;
  }
  if (last < text.length) out.push(text.slice(last));
  return out;
}

function splitRow(line: string): string[] {
  let trimmed = line.trim();
  if (trimmed.startsWith("|")) trimmed = trimmed.slice(1);
  if (trimmed.endsWith("|")) trimmed = trimmed.slice(0, -1);
  return trimmed.split("|").map((cell) => cell.trim());
}

function parseBlocks(text: string): ReactNode[] {
  const lines = text.replace(/\r\n/g, "\n").split("\n");
  const blocks: ReactNode[] = [];
  let i = 0;
  let key = 0;
  while (i < lines.length) {
    const line = lines[i];
    if (line.trim() === "") {
      i++;
      continue;
    }
    const fence = /^```\s*([\w.+-]*)\s*$/.exec(line.trimStart());
    if (fence) {
      const lang = fence[1] ?? "";
      const body: string[] = [];
      i++;
      while (i < lines.length && !/^```\s*$/.test(lines[i].trim())) {
        body.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      blocks.push(<CodeBlock key={key++} code={body.join("\n")} lang={lang} />);
      continue;
    }
    const heading = /^(#{1,4})\s+(.*)$/.exec(line);
    if (heading) {
      const level = heading[1].length;
      const content = renderInline(heading[2], `h${key}`);
      if (level === 1) blocks.push(<h1 key={key++}>{content}</h1>);
      else if (level === 2) blocks.push(<h2 key={key++}>{content}</h2>);
      else if (level === 3) blocks.push(<h3 key={key++}>{content}</h3>);
      else blocks.push(<h4 key={key++}>{content}</h4>);
      i++;
      continue;
    }
    if (/^\s*([-*_])\s*(\1\s*){2,}$/.test(line)) {
      blocks.push(<hr key={key++} />);
      i++;
      continue;
    }
    if (/^\s*>\s?/.test(line)) {
      const quoted: string[] = [];
      while (i < lines.length && /^\s*>\s?/.test(lines[i])) {
        quoted.push(lines[i].replace(/^\s*>\s?/, ""));
        i++;
      }
      blocks.push(
        <blockquote key={key++}>
          <p className="whitespace-pre-wrap">{renderInline(quoted.join("\n"), `q${key}`)}</p>
        </blockquote>,
      );
      continue;
    }
    if (/^\s*[-*+]\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\s*[-*+]\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*[-*+]\s+/, ""));
        i++;
      }
      blocks.push(
        <ul key={key++}>
          {items.map((item, idx) => (
            <li key={idx}>{renderInline(item, `ul${key}-${idx}`)}</li>
          ))}
        </ul>,
      );
      continue;
    }
    if (/^\s*\d+[.)]\s+/.test(line)) {
      const items: string[] = [];
      while (i < lines.length && /^\s*\d+[.)]\s+/.test(lines[i])) {
        items.push(lines[i].replace(/^\s*\d+[.)]\s+/, ""));
        i++;
      }
      blocks.push(
        <ol key={key++}>
          {items.map((item, idx) => (
            <li key={idx}>{renderInline(item, `ol${key}-${idx}`)}</li>
          ))}
        </ol>,
      );
      continue;
    }
    if (line.includes("|") && i + 1 < lines.length && /^\s*\|?(\s*:?-{3,}:?\s*\|)+\s*:?-{3,}:?\s*\|?\s*$/.test(lines[i + 1])) {
      const header = splitRow(line);
      i += 2;
      const rows: string[][] = [];
      while (i < lines.length && lines[i].trim() !== "" && lines[i].includes("|")) {
        rows.push(splitRow(lines[i]));
        i++;
      }
      blocks.push(
        <div className="tbl" key={key++}>
          <table>
            <thead>
              <tr>
                {header.map((cell, idx) => (
                  <th key={idx}>{renderInline(cell, `th${key}-${idx}`)}</th>
                ))}
              </tr>
            </thead>
            <tbody>
              {rows.map((row, r) => (
                <tr key={r}>
                  {header.map((_, c) => (
                    <td key={c}>{renderInline(row[c] ?? "", `td${key}-${r}-${c}`)}</td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>,
      );
      continue;
    }
    const paragraph: string[] = [];
    while (
      i < lines.length &&
      lines[i].trim() !== "" &&
      !lines[i].trimStart().startsWith("```") &&
      !/^(#{1,4})\s+/.test(lines[i]) &&
      !/^\s*>\s?/.test(lines[i]) &&
      !/^\s*[-*+]\s+/.test(lines[i]) &&
      !/^\s*\d+[.)]\s+/.test(lines[i]) &&
      !/^\s*([-*_])\s*(\1\s*){2,}$/.test(lines[i])
    ) {
      paragraph.push(lines[i]);
      i++;
    }
    blocks.push(
      <p key={key++} className="whitespace-pre-wrap">
        {renderInline(paragraph.join("\n"), `p${key}`)}
      </p>,
    );
  }
  return blocks;
}

export function Markdown({ text }: { text: string }) {
  return <div className="md">{parseBlocks(text)}</div>;
}

export function CopyButton({ text }: { text: string }) {
  const { label, copy } = useCopyFeedback();
  return (
    <button type="button" className="act" onClick={() => void copy(text)} title="Copy message">
      <Icon name="copy" size={14} />
      <span className="act-label">{label}</span>
    </button>
  );
}
