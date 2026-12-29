import { useEffect, useRef, useState } from "react";
import { type ChatItem } from "./api";
import { stepsSummary, toolWords } from "./activity";
import { Icon } from "./icons";
import type { ToolVisibility } from "./Settings";
import { cx } from "./ui";
import { ApprovalCard } from "./ApprovalCard";
import { ToolCard } from "./ToolCard";

export function ToolGroup({
  items,
  active,
  visibility,
  onDecide,
}: {
  items: ChatItem[];
  active: boolean;
  visibility: ToolVisibility;
  onDecide: (item: ChatItem, s: "approved" | "denied") => void;
}) {
  const pending = items.some((x) => x.type === "approval" && x.state === "pending");
  const [open, setOpen] = useState(visibility === "always" || active || pending);
  const [elapsed, setElapsed] = useState<number | null>(null);
  const [toggled, setToggled] = useState(false);
  const buttonRef = useRef<HTMLButtonElement>(null);
  // Times each run of the group; the duration is recorded when it ends.
  useEffect(() => {
    if (!active) return;
    const started = performance.now();
    return () => setElapsed(performance.now() - started);
  }, [active]);
  const [seen, setSeen] = useState({ active, pending, visibility });
  if (seen.active !== active || seen.pending !== pending || seen.visibility !== visibility) {
    setSeen({ active, pending, visibility });
    const started = active && (!seen.active || seen.visibility !== visibility);
    const asked = pending && !seen.pending;
    const pinned = visibility === "always" && seen.visibility !== "always";
    if (started || asked || pinned) setOpen(true);
    else if (seen.active && !active && visibility === "auto" && !toggled) setOpen(false);
  }
  const toolItems = items.filter((x): x is Extract<ChatItem, { type: "tool" }> => x.type === "tool");
  const failed = toolItems.filter((x) => x.ok === false).length;
  const current = toolItems.at(-1);
  const summary = stepsSummary(toolItems.map((x) => x.name));
  const label = pending
    ? "Waiting for you"
    : active
      ? `${current ? toolWords(current.name).doing : "Working"}…`
      : failed > 0
        ? `${summary} (${failed} didn't work)`
        : summary;
  const lastToolIndex = items.reduce((last, item, idx) => (item.type === "tool" ? idx : last), -1);
  return (
    <>
      <button
        ref={buttonRef}
        type="button"
        className={cx("tools", open && "open", active && "running")}
        aria-expanded={open}
        title={toolItems.length > 2 ? toolItems.map((x) => toolWords(x.name).done).join(", ") : undefined}
        onClick={() => {
          const next = !open;
          setToggled(true);
          setOpen(next);
          if (next) window.requestAnimationFrame(() => buttonRef.current?.scrollIntoView({ block: "start", behavior: "smooth" }));
        }}
      >
        {active && !pending ? (
          <span className="ring" aria-hidden="true" />
        ) : !pending ? (
          <Icon name={failed > 0 ? "x" : "check"} size={14} className={failed > 0 ? "step-failed" : "step-done"} />
        ) : null}
        <span className="sum">{label}</span>
        {!active && elapsed !== null && <span className="dur">{elapsed < 100 ? "<0.1s" : `${(elapsed / 1000).toFixed(1)}s`}</span>}
        <Icon name="chevron" size={14} className="chev" />
      </button>
      <div className="calls">
        {items.map((item, idx) => {
          if (item.type === "approval") return item.state === "pending" ? null : <ApprovalCard key={idx} item={item} onDecide={(s) => onDecide(item, s)} />;
          if (item.type === "tool") return <ToolCard key={idx} item={item} running={active && !pending && idx === lastToolIndex} unfinished={active && idx === lastToolIndex && item.ok === undefined} />;
          return null;
        })}
      </div>
    </>
  );
}
