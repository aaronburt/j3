import { useCallback, useEffect, useRef, useState } from "react";
import { collapseNetwork, describe, groupByDay, hostList } from "./activity";
import { ApiError, listActivity, type ActivityEntry, type ActivityKind, type ActivityStats, type ActivityStatus, type Session } from "./api";
import { displayTitle } from "./history";
import { Icon, type IconName } from "./icons";
import { clockTime, fullTime } from "./time";
import { Card, Pill, cx } from "./ui";
import type { Socket } from "./ws";

const filters: { value: ActivityKind; label: string }[] = [
  { value: "all", label: "Everything" },
  { value: "actions", label: "Actions" },
  { value: "scheduled", label: "Scheduled" },
  { value: "problems", label: "Problems" },
  { value: "network", label: "Network" },
];

const statusTone: Partial<Record<ActivityStatus, string>> = {
  failed: "bg-line text-err",
  denied: "bg-line text-warn",
  blocked: "bg-line text-err",
  cancelled: "bg-line text-muted",
  pending: "bg-line text-muted",
};

const statusLabel: Partial<Record<ActivityStatus, string>> = { pending: "no result yet" };

type Props = {
  socket: Socket | null;
  sessions: Session[];
  onOpen: (sessionId: string) => void;
};

export function Activity({ socket, sessions, onOpen }: Props) {
  const [kind, setKind] = useState<ActivityKind>("all");
  const [entries, setEntries] = useState<ActivityEntry[]>([]);
  const [next, setNext] = useState("");
  const [stats, setStats] = useState<ActivityStats | null>(null);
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
          if (page.last_24h) setStats(page.last_24h);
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

  // The network view is the raw log, so only the mixed views fold requests together.
  const items = kind === "network" ? entries.map((e) => ({ kind: "entry" as const, entry: e })) : collapseNetwork(entries);
  const days = groupByDay(items);
  const known = new Set(sessions.map((s) => s.id));

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-auto p-3 sm:p-4 md:p-6">
      {stats && (
        <div className="grid grid-cols-2 gap-3 sm:flex sm:flex-wrap">
          <Stat label="Actions (24h)" value={String(stats.actions)} />
          <Stat label="Scheduled runs (24h)" value={String(stats.scheduled_runs)} />
          <Stat label="Failed or denied (24h)" value={String(stats.problems)} tone={stats.problems ? "text-err" : undefined} />
          <Stat label="Blocked requests (24h)" value={String(stats.blocked)} tone={stats.blocked ? "text-err" : undefined} />
          <Stat label="Model spend (24h)" value={`$${stats.cost_usd.toFixed(2)}`} />
        </div>
      )}
      <div className="flex flex-wrap items-center gap-2">
        <div role="group" aria-label="Activity filter" className="flex flex-1 flex-wrap gap-2">
          {filters.map((f) => (
            <button
              key={f.value}
              type="button"
              aria-pressed={kind === f.value}
              onClick={() => {
                if (f.value === kind) return;
                setEntries([]);
                setNext("");
                setLoading(true);
                setKind(f.value);
              }}
              className={cx("btn", kind === f.value && "primary")}
            >
              {f.label}
            </button>
          ))}
        </div>
        <button type="button" className="btn" disabled={loading} onClick={() => load("")}>
          Refresh
        </button>
      </div>
      {error && (
        <div role="alert" className="err-card">
          {error}
        </div>
      )}
      {days.map((d) => (
        <section key={d.day} aria-label={d.day} className="flex flex-col gap-2">
          <h2 className="text-[11px] font-bold uppercase tracking-wider text-muted">{d.day}</h2>
          <Card className="overflow-hidden">
            {d.items.map((item) =>
              item.kind === "entry" ? (
                <Entry key={item.entry.id} entry={item.entry} canOpen={known.has(item.entry.session_id ?? "")} onOpen={onOpen} />
              ) : item.entries.length === 1 ? (
                <Entry key={item.id} entry={item.entries[0]} canOpen={false} onOpen={onOpen} />
              ) : (
                <NetworkGroup key={item.id} entries={item.entries} />
              ),
            )}
          </Card>
        </section>
      ))}
      {entries.length === 0 && !error && (
        <div className="py-6 text-center text-muted">
          {loading ? "Loading…" : next ? "Nothing in the latest history." : "Nothing here yet."}
        </div>
      )}
      {next && (
        <button type="button" className="btn self-center" disabled={loading} onClick={() => load(next)}>
          {loading ? "Loading…" : "Load older"}
        </button>
      )}
    </div>
  );
}

function Summary({ icon, title, detail, meta, at, status }: { icon: IconName; title: string; detail: string; meta: string; at: string; status: ActivityStatus }) {
  const tone = statusTone[status];
  return (
    <>
      <Icon name={icon} className="text-muted" />
      <span className="min-w-0 flex-1">
        <span className="flex flex-wrap items-center gap-x-2">
          <span className="font-semibold">{title}</span>
          {tone && <Pill className={tone}>{statusLabel[status] ?? status}</Pill>}
        </span>
        {detail && <span className="block truncate font-mono text-[13px]">{detail}</span>}
        {meta && <span className="block truncate text-xs text-muted">{meta}</span>}
      </span>
      <time className="shrink-0 text-xs text-muted" dateTime={at} title={fullTime(at)}>
        {clockTime(at)}
      </time>
    </>
  );
}

const rowClass = "border-t border-line first:border-t-0";
const summaryClass = "flex cursor-pointer list-none items-center gap-3 px-4 py-2.5";

function Entry({ entry, canOpen, onOpen }: { entry: ActivityEntry; canOpen: boolean; onOpen: (id: string) => void }) {
  const { title, icon } = describe(entry);
  const chat = entry.session ? displayTitle({ title: entry.session }) : "";
  const origin = entry.scheduled ? `Scheduled · ${chat}` : chat;
  const meta = entry.type === "network" ? `from ${entry.source}` : entry.chat_deleted ? `${origin} · chat deleted` : origin;
  const summary = <Summary icon={icon} title={title} detail={entry.summary} meta={meta} at={entry.created_at} status={entry.status} />;
  if (entry.type === "network") return <div className={cx(rowClass, "flex items-center gap-3 px-4 py-2.5")}>{summary}</div>;
  return (
    <details className={rowClass}>
      <summary className={summaryClass}>{summary}</summary>
      <div className="flex flex-col gap-2 px-4 pb-3">
        {entry.arguments && <Block label={entry.type === "run" ? "Prompt" : "Input"} text={entry.arguments} />}
        {entry.result && <Block label="Result" text={entry.result} />}
        {canOpen && (
          <div>
            <button type="button" className="btn" onClick={() => onOpen(entry.session_id!)}>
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
    <details className={rowClass}>
      <summary className={summaryClass}>
        <Summary
          icon="network"
          title={`${entries.length} network requests${blocked ? " blocked" : ""}`}
          detail={hostList(entries)}
          meta=""
          at={entries[0].created_at}
          status={entries[0].status}
        />
      </summary>
      <ul className="px-4 pb-3 font-mono text-[13px]">
        {entries.map((e) => (
          <li key={e.id} className="flex gap-3">
            <span className="min-w-0 flex-1 truncate">{e.summary}</span>
            <span className="shrink-0 text-xs text-muted">{e.source}</span>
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

function Stat({ label, value, tone }: { label: string; value: string; tone?: string }) {
  return (
    <Card className="min-w-0 flex-1 basis-[140px] px-3 py-3 sm:px-4">
      <div className="text-[11px] font-bold uppercase tracking-wider text-muted">{label}</div>
      <div className={cx("text-lg font-bold", tone)}>{value}</div>
    </Card>
  );
}
