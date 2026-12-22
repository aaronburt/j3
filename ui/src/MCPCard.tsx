import { useCallback, useEffect, useState } from "react";
import {
  ApiError,
  getMCPStatus,
  listMCPServers,
  putMCPServers,
  reconnectMCPServer,
  refreshMCPServer,
  testMCPServer,
  type MCPServerJSON,
  type MCPStatusJSON,
} from "./api";
import { Card, IconButton, Row, cx, inputClass } from "./ui";

function stateDot(state?: string): string {
  if (!state) return "bg-muted";
  const s = state.toLowerCase();
  if (s === "healthy") return "bg-ok";
  if (s === "degraded" || s === "connecting") return "bg-warn";
  return "bg-err";
}

function parseHeaders(raw: string): { headers?: Record<string, string>; error?: string } {
  const trimmed = raw.trim();
  if (!trimmed) return {};
  const headers: Record<string, string> = {};
  for (const line of trimmed.split("\n")) {
    const entry = line.trim();
    if (!entry) continue;
    const idx = entry.indexOf(":");
    if (idx <= 0) return { error: `Invalid header line: ${entry}` };
    const key = entry.slice(0, idx).trim();
    const val = entry.slice(idx + 1).trim();
    if (!key) return { error: `Invalid header line: ${entry}` };
    headers[key] = val;
  }
  return { headers };
}

function byName(list: MCPStatusJSON[]): Record<string, MCPStatusJSON> {
  const map: Record<string, MCPStatusJSON> = {};
  for (const s of list) map[s.name] = s;
  return map;
}

export function MCPCard() {
  const [servers, setServers] = useState<MCPServerJSON[]>([]);
  const [statuses, setStatuses] = useState<Record<string, MCPStatusJSON>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [name, setName] = useState("");
  const [url, setUrl] = useState("");
  const [headersRaw, setHeadersRaw] = useState("");

  // Status is best-effort.
  const refreshStatus = useCallback(() => {
    getMCPStatus().then(
      (list) => setStatuses(byName(list)),
      () => {},
    );
  }, []);

  useEffect(() => {
    void listMCPServers().then(setServers, () => {});
    refreshStatus();
  }, [refreshStatus]);

  const buildDraft = (): MCPServerJSON | null => {
    const trimmedName = name.trim();
    const trimmedURL = url.trim();
    if (!trimmedName || !trimmedURL) {
      setError("Server name and URL are required.");
      return null;
    }
    const parsed = parseHeaders(headersRaw);
    if (parsed.error) {
      setError(parsed.error);
      return null;
    }
    return { name: trimmedName, url: trimmedURL, headers: parsed.headers };
  };

  const handleTest = async () => {
    setError("");
    setNotice("");
    const draft = buildDraft();
    if (!draft) return;
    setBusy(true);
    try {
      const res = await testMCPServer(draft);
      if (res.ok) {
        setNotice(`Connected: ${res.tool_count} tool(s), ${res.resource_count} resource(s).`);
      } else {
        setError(res.error || "Connection test failed.");
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Connection test failed.");
    } finally {
      setBusy(false);
    }
  };

  const handleSave = async () => {
    setError("");
    setNotice("");
    const draft = buildDraft();
    if (!draft) return;
    setBusy(true);
    try {
      const next = [...servers.filter((s) => s.name !== draft.name), draft];
      const saved = await putMCPServers(next);
      setServers(saved);
      setName("");
      setUrl("");
      setHeadersRaw("");
      setNotice(`Saved MCP server "${draft.name}".`);
      refreshStatus();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not save MCP server.");
    } finally {
      setBusy(false);
    }
  };

  const handleRemove = async (serverName: string) => {
    setError("");
    setNotice("");
    setBusy(true);
    try {
      const saved = await putMCPServers(servers.filter((s) => s.name !== serverName));
      setServers(saved);
      setStatuses((prev) => {
        const copy = { ...prev };
        delete copy[serverName];
        return copy;
      });
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not remove MCP server.");
    } finally {
      setBusy(false);
    }
  };

  const handleRefresh = async (serverName: string) => {
    setError("");
    setNotice("");
    setBusy(true);
    try {
      const res = await refreshMCPServer(serverName);
      setNotice(`Refreshed "${serverName}": ${res.tool_count} tool(s).`);
      await refreshStatus();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : `Could not refresh "${serverName}".`);
    } finally {
      setBusy(false);
    }
  };

  const handleReconnect = async (serverName: string) => {
    setError("");
    setNotice("");
    setBusy(true);
    try {
      await reconnectMCPServer(serverName);
      setNotice(`Reconnected "${serverName}".`);
      await refreshStatus();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : `Could not reconnect "${serverName}".`);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="min-w-0 flex-1 basis-full sm:basis-[360px]">
      <div className="flex items-center justify-between gap-2 px-4 py-3.5">
        <span className="font-bold">MCP servers</span>
        <button
          type="button"
          className="text-[11px] font-semibold text-muted hover:text-ink disabled:opacity-50"
          disabled={busy}
          onClick={() => refreshStatus()}
        >
          Refresh status
        </button>
      </div>
      {servers.length === 0 && <div className="px-4 pb-3 text-xs text-muted">No MCP servers configured.</div>}
      {servers.map((srv) => {
        const st = statuses[srv.name];
        return (
          <Row key={srv.name} className="flex-wrap">
            <span className={cx("h-2 w-2 shrink-0 rounded-full", stateDot(st?.state))} title={st?.state ?? "unknown"} />
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <div className="flex items-center gap-2">
                <b className="font-mono text-xs">{srv.name}</b>
                {st && (
                  <span className="text-[11px] text-muted">
                    {st.state} · {st.tool_count} tools · {st.resource_count} res
                  </span>
                )}
              </div>
              <span className="truncate font-mono text-[11px] text-muted">{srv.url}</span>
              {st?.last_failure && <span className="text-[11px] text-err">{st.last_failure}</span>}
            </div>
            <div className="flex items-center gap-1">
              <button
                type="button"
                className="rounded border border-line px-2 py-1 text-[11px] font-semibold text-muted hover:text-ink disabled:opacity-50"
                disabled={busy}
                onClick={() => void handleRefresh(srv.name)}
              >
                Refresh
              </button>
              <button
                type="button"
                className="rounded border border-line px-2 py-1 text-[11px] font-semibold text-muted hover:text-ink disabled:opacity-50"
                disabled={busy}
                onClick={() => void handleReconnect(srv.name)}
              >
                Reconnect
              </button>
              <IconButton icon="trash" label={`Remove ${srv.name}`} disabled={busy} onClick={() => void handleRemove(srv.name)} />
            </div>
          </Row>
        );
      })}
      <div className="flex flex-col gap-2 border-t border-line px-4 py-3.5">
        <input
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="Server name (lowercase, digits, _)"
          className={cx(inputClass, "font-mono")}
        />
        <input
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          placeholder="https://mcp.example.com/mcp"
          className={cx(inputClass, "font-mono")}
        />
        <textarea
          rows={2}
          value={headersRaw}
          onChange={(e) => setHeadersRaw(e.target.value)}
          placeholder="Optional headers (one per line: Header: value)"
          className={cx(inputClass, "h-auto py-2 font-mono text-xs")}
        />
        {error && <div role="alert" className="text-xs text-err">{error}</div>}
        {notice && <div className="text-xs text-ok">{notice}</div>}
        <div className="flex gap-2">
          <button
            type="button"
            disabled={busy || !name.trim() || !url.trim()}
            onClick={() => void handleTest()}
            className="flex h-10 flex-1 items-center justify-center rounded-[10px] border border-line font-semibold disabled:opacity-50"
          >
            Test connection
          </button>
          <button
            type="button"
            disabled={busy || !name.trim() || !url.trim()}
            onClick={() => void handleSave()}
            className="flex h-10 flex-1 items-center justify-center rounded-[10px] bg-accent font-semibold text-on disabled:opacity-50"
          >
            Save server
          </button>
        </div>
      </div>
    </Card>
  );
}
