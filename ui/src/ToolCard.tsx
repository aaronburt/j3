import { useState } from "react";
import { toolWords } from "./activity";
import { Icon } from "./icons";
import { useCopyFeedback } from "./markdown";
import { parseArguments, type ToolItem } from "./messages";

function stripExitMarker(lines: string[]): string[] {
  const out = lines.filter((line) => !/^\[exit -?\d+\]$/.test(line.trim()));
  while (out.length > 0 && out[out.length - 1] === "") out.pop();
  return out;
}

function toolCommand(item: ToolItem): string {
  if (item.name === "shell_exec") return item.arg || "(empty command)";
  if (item.kind === "search") return `web_search ${JSON.stringify(item.arg)}`;
  if (item.kind === "fetch") return `web_fetch ${item.arg}`;
  return item.arg ? `${item.name} ${item.arg}` : item.name;
}

function toolStatus(item: ToolItem): string {
  if (!item.summary || item.summary.length > 24) return "";
  if (item.kind === "shell" && !/^\[exit -?\d+\]$/.test(item.summary)) return "";
  return item.summary;
}

function terminalOutput(item: ToolItem): string {
  if (item.kind === "search") {
    return (item.results ?? []).map((result, i) => `${i + 1}. ${result.title}\n   ${result.url}\n   ${result.snippet}`).join("\n");
  }
  if (item.kind === "fetch") {
    return [item.body[0] ?? "", item.body[1] ? `source: ${item.body[1]}` : ""].filter(Boolean).join("\n");
  }
  return stripExitMarker(item.body).join("\n");
}

// The one line shown for a closed call.
function toolBrief(item: ToolItem): string {
  let text = item.arg;
  if (text.startsWith("{")) {
    const args = parseArguments(text);
    const named = args && [args.name, args.title, args.path, args.url, args.query].find((v) => typeof v === "string" && v !== "");
    if (typeof named === "string") text = named;
  }
  return text.split("\n")[0];
}

export function ToolCard({ item, running, unfinished }: { item: ToolItem; running?: boolean; unfinished?: boolean }) {
  const [open, setOpen] = useState(false);
  const { label, copy } = useCopyFeedback();
  const command = toolCommand(item);
  const status = toolStatus(item);
  const output = terminalOutput(item);
  const transcript = output ? `$ ${command}\n${output}` : item.summary ? `$ ${command}\n${item.summary}` : `$ ${command}`;
  const results = item.results ?? [];
  const fetched = item.body[0] ?? "";
  const source = item.body[1] ?? "";
  return (
    <div>
      <button type="button" className="tool-row" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
        <Icon name="chevronRight" size={12} className="chev" />
        <b title={item.name}>{toolWords(item.name)[unfinished ? "doing" : "done"]}</b>
        <span className="brief">{toolBrief(item)}</span>
        {running && <span className="ring" aria-hidden="true" />}
        {item.ok === false && <span className="failed">{status || "failed"}</span>}
      </button>
      {open && (
        <div className="codeblock tool-term">
          <button type="button" className="term-copy" title="Copy command and output" aria-label="Copy command and output" onClick={() => void copy(transcript)}>
            {label}
          </button>
          <pre><code>
            <span className="term-cmd"><span className="term-prompt">$</span> {command}</span>
            {item.kind === "search" ? (
              results.length > 0 ? (
                <>
                  {results.map((result, i) => (
                    <span className="term-result" key={i}>
                      <span className="term-result-head">
                        <span className="term-index">{i + 1}.</span> {result.title}
                      </span>
                      <span className="term-result-url">{result.url}</span>
                      <span className="term-result-snippet">{result.snippet}</span>
                    </span>
                  ))}
                  {running && <span className="term-cursor" aria-hidden="true" />}
                </>
              ) : running ? (
                <span className="term-cursor" aria-hidden="true" />
              ) : (
                <span className="term-muted">{item.summary || "no results"}</span>
              )
            ) : item.kind === "fetch" ? (
              <>
                {fetched && <span className="term-note"># extracted text · untrusted content</span>}
                {fetched && <span className="term-output">{fetched}</span>}
                {source && <span className="term-source">source: {source}</span>}
                {running && <span className="term-cursor" aria-hidden="true" />}
                {!fetched && !running && <span className="term-muted">{item.summary || "(no text)"}</span>}
              </>
            ) : (
              <>
                {output && <span className="term-output">{output}</span>}
                {running && <span className="term-cursor" aria-hidden="true" />}
                {!output && !running && <span className="term-muted">(no output)</span>}
              </>
            )}
          </code></pre>
        </div>
      )}
    </div>
  );
}
