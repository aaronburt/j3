import { useState } from "react";
import { type ChatItem } from "./api";
import { Icon } from "./icons";
import { approvalSummary } from "./approvalSummary";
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

export function ApprovalCard({ item, onDecide }: { item: Extract<ChatItem, { type: "approval" }>; onDecide: (s: "approved" | "denied") => void }) {
  const risk = toolRisk(item.tool, item.diff);
  const summary = approvalSummary(item.tool, item.diff);
  const high = risk.cls === "risk-high";
  const [open, setOpen] = useState(summary.open || high || !!item.reason);
  const pending = item.state === "pending";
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
            <button type="button" className="btn danger" onClick={() => onDecide("denied")}>
              Don't allow
            </button>
            <button type="button" className="btn primary" title="Allow once (Ctrl/⌘+Enter)" onClick={() => onDecide("approved")}>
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
          <pre>{item.diff}</pre>
          {item.state === "denied" && <p>The agent was told "Denied by user".</p>}
          {item.state === "cancelled" && <p>This approval is no longer active.</p>}
        </div>
      )}
    </div>
  );
}
