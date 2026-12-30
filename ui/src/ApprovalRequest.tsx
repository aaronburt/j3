import { useState } from "react";
import { ApiError, type ApprovalJSON } from "./api";
import { toolWords } from "./activity";
import { approvalDetail, runsWhere } from "./approvalSummary";

export type Decide = (approval: ApprovalJSON, approve: boolean, always?: boolean) => Promise<void>;

/** What Jammy asks for, as a sentence: "Jammy wants to run a command". */
export function approvalTitle(approval: ApprovalJSON): string {
  const { ask } = toolWords(approval.tool);
  return `Jammy wants to ${ask.charAt(0).toLowerCase()}${ask.slice(1)}`;
}

type Props = {
  approval: ApprovalJSON;
  onDecide: Decide;
  onOpenChat: (sessionId: string) => void;
  /** Reloads the waiting requests once this one is answered. */
  refresh: () => void;
};

/** The whole request and the buttons that answer it, for Home and the notification panel. */
export function ApprovalRequest({ approval, onDecide, onOpenChat, refresh }: Props) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const { main, rest } = approvalDetail(approval.preview);
  const where = runsWhere(approval.tool);

  const decide = (approve: boolean, always?: boolean) => {
    setBusy(true);
    setError("");
    onDecide(approval, approve, always)
      .catch((err: unknown) => setError(err instanceof ApiError ? err.message : "Could not answer the request."))
      .finally(() => {
        setBusy(false);
        refresh();
      });
  };

  return (
    <div className="approval-request">
      {approval.reason && <div className="approval-request-reason">{approval.reason}</div>}
      <pre>{main}</pre>
      {rest.length > 0 && <pre>{rest.join("\n")}</pre>}
      {where && <div className="approval-request-where">{where}</div>}
      {approval.can_always && <div className="approval-request-where">Always allow lasts until this script is edited.</div>}
      {error && (
        <div role="alert" className="screen-error">
          {error}
        </div>
      )}
      <div className="approval-request-actions">
        <button type="button" className="pbtn text" onClick={() => onOpenChat(approval.session_id)}>
          Open chat
        </button>
        <button type="button" className="pbtn" disabled={busy} onClick={() => decide(false)}>
          Don't allow
        </button>
        {approval.can_always && (
          <button type="button" className="pbtn" disabled={busy} onClick={() => decide(true, true)}>
            Always allow
          </button>
        )}
        <button type="button" className="pbtn primary" disabled={busy} onClick={() => decide(true)}>
          Allow once
        </button>
      </div>
    </div>
  );
}
