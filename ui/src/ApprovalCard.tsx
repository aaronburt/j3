import { useEffect, useRef, useState } from "react";
import { type ChatItem } from "./api";
import { Icon } from "./icons";
import { approvalDetail, approvalSummary } from "./approvalSummary";
import { cx } from "./ui";

function toolRisk(tool: string, diff: string): { label: string; cls: string } {
  if (tool === "shell_exec") {
    if (/(^|[;&|]\s*)(rm\s+-rf|sudo|mkfs|dd\s+if=|shutdown|reboot)/i.test(diff)) return { label: "High risk", cls: "risk-high" };
    return { label: "Shell", cls: "risk-medium" };
  }
  if (tool === "apt_install") return { label: "Install", cls: "risk-medium" };
  if (tool === "web_fetch" || tool === "browser_open") return { label: "Network", cls: "risk-check" };
  if (tool === "browser_click" || tool === "browser_fill") return { label: "Web action", cls: "risk-medium" };
  if (tool === "file_write" || tool === "file_patch" || tool.startsWith("memory_") || tool === "skill_save") {
    return { label: "Write", cls: "risk-medium" };
  }
  return { label: "Review", cls: "risk-low" };
}

// How long a newly shown card ignores its buttons, so the second half of a
// double click cannot answer a request nobody has read.
const settleMs = 500;

// Lines or characters past which the card's text boxes are likely to scroll.
const scrollLines = 9;
const scrollChars = 600;

export function ApprovalCard({
  item,
  onDecide,
  settle = false,
}: {
  item: Extract<ChatItem, { type: "approval" }>;
  onDecide: (s: "approved" | "denied", always?: boolean) => void;
  settle?: boolean;
}) {
  const risk = toolRisk(item.tool, item.diff);
  const summary = approvalSummary(item.tool, item.diff);
  const high = risk.cls === "risk-high";
  const [open, setOpen] = useState(summary.open || high || !!item.reason || !!item.canAlways);
  const pending = item.state === "pending";
  const { main, rest } = approvalDetail(item.diff);
  // A file's text is shown as written, without its argument name.
  const extra = item.tool === "file_write" && rest.length === 1 ? rest[0].replace(/^content: /, "") : rest.join("\n");
  const full = extra ? `${main}\n${extra}` : main;
  const lines = full.split("\n").length;
  const shownAt = useRef(0);
  useEffect(() => {
    shownAt.current = performance.now();
  }, []);
  const answer = (s: "approved" | "denied", always?: boolean) => {
    if (settle && performance.now() - shownAt.current < settleMs) return;
    onDecide(s, always);
  };
  return (
    <div className="approval-card compact">
      <div className="approval-line">
        <button type="button" className="approval-toggle" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
          <Icon name="chevronRight" size={12} className="chev" />
          <span>
            <b>{pending ? `${summary.title}?` : summary.title}</b> <span className="detail">{summary.detail}</span>
          </span>
        </button>
        {high && <span className={cx("risk", risk.cls)}>{risk.label}</span>}
        {pending && (
          <div className="approval-actions">
            <button type="button" className="btn danger" onClick={() => answer("denied")}>
              Don't allow
            </button>
            {item.canAlways && (
              <button type="button" className="btn" onClick={() => answer("approved", true)}>
                Always allow
              </button>
            )}
            <button type="button" className="btn primary" onClick={() => answer("approved")}>
              Allow once
            </button>
          </div>
        )}
        {item.state === "approved" && <span className="approval-outcome text-ok">Approved</span>}
        {item.state === "denied" && <span className="approval-outcome text-err">Denied</span>}
        {item.state === "cancelled" && <span className="approval-outcome text-muted">Cancelled</span>}
      </div>
      {open && (
        <div className="approval-body">
          <div className="row">
            <code>{item.tool}</code>
            {!high && <span className={cx("risk", risk.cls)}>{risk.label}</span>}
          </div>
          <p>{item.note}</p>
          {item.reason && (
            <p className="approval-reason">
              <b>Classifier:</b> {item.reason}
            </p>
          )}
          <pre>{main}</pre>
          {extra && <pre>{extra}</pre>}
          {(lines > scrollLines || full.length > scrollChars) && <p>{lines > 1 ? `${lines} lines` : "Long text"} · scroll to read all</p>}
          {pending && item.canAlways && <p>Always allow lasts until this script is edited.</p>}
          {item.state === "denied" && <p>The agent was told "Denied by user".</p>}
          {item.state === "cancelled" && <p>This approval is no longer active.</p>}
        </div>
      )}
    </div>
  );
}
