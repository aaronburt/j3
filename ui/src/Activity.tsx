import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { collapseNetwork, describe, groupByDay, hostList } from "./activity";
import { ApiError, listActivity, type ActivityEntry, type ActivityKind, type ActivityStatus, type Session } from "./api";
import { displayTitle } from "./history";
import { Icon, type IconName } from "./icons";
import { clockTime, fullTime } from "./time";
import type { Socket } from "./ws";

const filters: { value: ActivityKind; label: string }[] = [
  { value: "all", label: "Everything" },
  { value: "actions", label: "Actions" },
  { value: "scheduled", label: "Scheduled" },
  { value: "problems", label: "Problems" },
  { value: "network", label: "Network" },
];

// What the phone says under a title when a step did not simply work.
const statusNote: Partial<Record<ActivityStatus, string>> = {
  failed: "Didn't work",
  denied: "Not allowed",
  cancelled: "Cancelled",
  pending: "No result yet",
};

type Props = {
  /** What the Network filter shows in place of the feed, or null for the feed. */
  network: ReactNode;
  onNetwork: (show: boolean) => void;
  socket: Socket | null;
  sessions: Session[];
  onOpen: (sessionId: string) => void;
};

export function Activity({ network, onNetwork, socket, sessions, onOpen }: Props) {
  const [kind, setKind] = useState<ActivityKind>("all");
  const [entries, setEntries] = useState<ActivityEntry[]>([]);
  const [next, setNext] = useState("");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  // Each load of the first page starts a new generation; late replies from older ones are dropped.
  const generation = useRef(0);
  // Once older pages are on screen, live events must not throw them away.
  const paged = useRef(false);

  const fetchPage = useCallback(
    (before: string) => {
      const mine = before ? generation.current : ++generation.current;
      paged.current = before !== "";
      listActivity(kind, before).then(
        (page) => {
          if (mine !== generation.current) return;
          setEntries((old) => (before ? [...old, ...page.entries] : page.entries));
          setNext(page.next ?? "");
          setError("");
          setLoading(false);
        },
        (err: unknown) => {
          if (mine !== generation.current) return;
          setError(err instanceof ApiError ? err.message : "Could not load activity.");
          setLoading(false);
        },
      );
    },
    [kind],
  );

  const load = useCallback(
    (before: string) => {
      setLoading(true);
      fetchPage(before);
    },
    [fetchPage],
  );

  // loading is already true here: on mount, and when the filter buttons change the kind.
  useEffect(() => {
    fetchPage("");
  }, [fetchPage]);

  useEffect(() => {
    if (!socket) return;
    let timer: number | undefined;
    const off = socket.onEvent((event) => {
      if (event.type !== "tool_end" && event.type !== "turn_done" && event.type !== "cron_completed" && event.type !== "egress_blocked") return;
      if (timer !== undefined) return;
      timer = window.setTimeout(() => {
        timer = undefined;
        if (!paged.current) load("");
      }, 1000);
    });
    return () => {
      window.clearTimeout(timer);
      off();
    };
  }, [socket, load]);

  const days = groupByDay(collapseNetwork(entries));
  const known = new Set(sessions.map((s) => s.id));

  return (
    <>
      <div className="activity-bar">
        <div role="group" aria-label="Activity filter" className="filters">
          {filters.map((f) => (
            <button
              key={f.value}
              type="button"
              aria-pressed={(network ? "network" : kind) === f.value}
              onClick={() => {
                onNetwork(f.value === "network");
                if (f.value === "network" || f.value === kind) return;
                setEntries([]);
                setNext("");
                setLoading(true);
                setKind(f.value);
              }}
            >
              {f.label}
            </button>
          ))}
        </div>
        {!network && (
          <button type="button" className="pbtn text" disabled={loading} onClick={() => load("")}>
            Refresh
          </button>
        )}
      </div>
      {network ?? (
        <div className="activity-feed">
          {error && (
            <div role="alert" className="err-card">
              {error}
            </div>
          )}
          {days.map((d) => (
            <section key={d.day} aria-label={d.day} className="activity-day">
              <h2>{d.day}</h2>
              {d.items.map((item) =>
                item.kind === "entry" ? (
                  <Entry key={item.entry.id} entry={item.entry} canOpen={known.has(item.entry.session_id ?? "")} onOpen={onOpen} />
                ) : item.entries.length === 1 ? (
                  <Entry key={item.id} entry={item.entries[0]} canOpen={false} onOpen={onOpen} />
                ) : (
                  <NetworkGroup key={item.id} entries={item.entries} />
                ),
              )}
            </section>
          ))}
          {entries.length === 0 && !error && (
            <div className="py-6 text-center text-muted">
              {loading ? "Loading…" : next ? "Nothing in the latest history." : "Nothing here yet."}
            </div>
          )}
          {next && (
            <button type="button" className="pbtn text self-start" disabled={loading} onClick={() => load(next)}>
              {loading ? "Loading…" : "Show older"}
            </button>
          )}
        </div>
      )}
    </>
  );
}

function iconFor(tool: string | undefined, type: ActivityEntry["type"], status: ActivityStatus): IconName {
  if (type === "network") return "activity";
  if (tool === "shell_exec" || tool === "ssh_exec") return "terminal";
  if (status === "failed" || status === "denied") return "x";
  return "check";
}

function Summary({ icon, title, detail, meta, at, status }: { icon: IconName; title: string; detail: string; meta: string; at: string; status: ActivityStatus }) {
  const note = statusNote[status];
  return (
    <>
      <Icon name={icon} size={20} className="activity-icon" />
      <span className="activity-text">
        <b>{title}</b>
        {note && <span className="activity-note">{note}</span>}
        {detail && <span className="activity-detail">{detail}</span>}
        <span className="activity-meta">
          <time dateTime={at} title={fullTime(at)}>
            {clockTime(at)}
          </time>
          {meta && ` · ${meta}`}
        </span>
      </span>
    </>
  );
}

function Entry({ entry, canOpen, onOpen }: { entry: ActivityEntry; canOpen: boolean; onOpen: (id: string) => void }) {
  const { title } = describe(entry);
  const icon = iconFor(entry.tool, entry.type, entry.status);
  const chat = entry.session ? displayTitle({ title: entry.session }) : "";
  const origin = entry.scheduled && chat ? `Scheduled · ${chat}` : chat;
  const meta = entry.type === "network" ? `from ${entry.source}` : entry.chat_deleted ? `${origin} · chat deleted` : origin;
  const summary = <Summary icon={icon} title={title} detail={entry.summary} meta={meta} at={entry.created_at} status={entry.status} />;
  if (entry.type === "network") return <div className="flat-card activity-row">{summary}</div>;
  return (
    <details className="flat-card">
      <summary className="activity-row">{summary}</summary>
      <div className="activity-more">
        {entry.arguments && <Block label={entry.type === "run" ? "Prompt" : "Input"} text={entry.arguments} />}
        {entry.result && <Block label="Result" text={entry.result} />}
        {canOpen && (
          <div>
            <button type="button" className="pbtn" onClick={() => onOpen(entry.session_id!)}>
              Open chat
            </button>
          </div>
        )}
      </div>
    </details>
  );
}

function NetworkGroup({ entries }: { entries: ActivityEntry[] }) {
  const blocked = entries[0].status === "blocked";
  return (
    <details className="flat-card">
      <summary className="activity-row">
        <Summary
          icon="activity"
          title={`${entries.length} network requests${blocked ? " blocked" : ""}`}
          detail={hostList(entries)}
          meta=""
          at={entries[0].created_at}
          status={entries[0].status}
        />
      </summary>
      <ul className="activity-hosts">
        {entries.map((e) => (
          <li key={e.id}>
            <span>{e.summary}</span>
            <small>{e.source}</small>
          </li>
        ))}
      </ul>
    </details>
  );
}

function Block({ label, text }: { label: string; text: string }) {
  return (
    <div>
      <div className="text-[11px] font-bold uppercase tracking-wider text-muted">{label}</div>
      <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-words rounded-[10px] bg-code p-3 font-mono text-xs text-codefg">{text}</pre>
    </div>
  );
}
