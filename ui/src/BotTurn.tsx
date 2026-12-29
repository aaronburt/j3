import { useState, type ReactNode } from "react";
import { type CardAnswer, type ChatItem } from "./api";
import { cardText } from "./cards";
import { Jar } from "./icons";
import { CopyButton, Markdown } from "./markdown";
import { ReplyCard } from "./ReplyCard";
import type { ToolVisibility } from "./Settings";
import { clockTime, fullTime } from "./time";
import { cx } from "./ui";
import { ToolGroup } from "./ToolGroup";
import { AttachedMedia } from "./AttachedMedia";
import { DeleteButton } from "./DeleteButton";
import { SpeakButton } from "./SpeakButton";

export function BotTurn({
  items,
  active,
  last,
  model,
  toolVisibility,
  audioOutEnabled,
  onDecide,
  onAnswer,
  onDelete,
}: {
  items: ChatItem[];
  active: boolean;
  last: boolean;
  model?: string;
  toolVisibility: ToolVisibility;
  audioOutEnabled: boolean;
  onDecide: (item: ChatItem, s: "approved" | "denied") => void;
  onAnswer: (answer: CardAnswer, change: boolean) => boolean;
  onDelete?: () => void;
}) {
  const [showMeta, setShowMeta] = useState(false);
  const lastItem = items[items.length - 1];
  const streamingIndex = active && lastItem?.type === "assistant" ? items.length - 1 : -1;
  const assistantItems = items.filter((x): x is Extract<ChatItem, { type: "assistant" }> => x.type === "assistant" && x.text !== "");
  const copyValue = items.flatMap((x) => (x.type === "assistant" && x.text !== "" ? [x.text] : x.type === "card" ? [cardText(x.card)] : [])).join("\n\n");
  let tokensIn = 0;
  let tokensOut = 0;
  let cost = 0;
  let hasStats = false;
  for (const item of items) {
    if (item.type !== "assistant") continue;
    if (item.tokensIn !== undefined || item.tokensOut !== undefined) hasStats = true;
    tokensIn += item.tokensIn ?? 0;
    tokensOut += item.tokensOut ?? 0;
    cost += item.costUsd ?? 0;
  }
  const statLabel = `${tokensIn + tokensOut} tokens · $${cost.toFixed(4)}`;
  const pending = items.some((x) => x.type === "approval" && x.state === "pending");
  const jarClass = active ? (pending ? "think" : lastItem?.type === "assistant" ? "write" : "tool") : "";
  const body: ReactNode[] = [];
  for (let i = 0; i < items.length; ) {
    const item = items[i];
    if (item.type === "tool" || item.type === "approval") {
      const group: ChatItem[] = [];
      let j = i;
      while (j < items.length && (items[j].type === "tool" || items[j].type === "approval")) {
        group.push(items[j]);
        j++;
      }
      if (toolVisibility !== "hidden") {
        body.push(
          <ToolGroup
            key={`tools-${i}`}
            items={group}
            active={active && j === items.length}
            visibility={toolVisibility}
            onDecide={onDecide}
          />,
        );
      }
      group.forEach((entry, k) => {
        if (entry.type === "tool" && entry.attachments?.length) {
          body.push(<AttachedMedia key={`media-${i + k}`} attachments={entry.attachments} />);
        }
      });
      i = j;
      continue;
    }
    if (item.type === "card") {
      body.push(<ReplyCard key={`card-${item.card.id}`} card={item.card} onAnswer={onAnswer} />);
    }
    if (item.type === "assistant") {
      const streaming = i === streamingIndex;
      body.push(
        <div className="parts" key={`text-${i}`}>
          <Markdown text={item.text} />
          {streaming && <span className="stream-caret" aria-hidden="true" />}
        </div>,
      );
    }
    i++;
  }
  const botAt = assistantItems.length > 0 ? assistantItems[assistantItems.length - 1].at : undefined;
  if (copyValue || hasStats) {
    body.push(
      <div className={cx("foot", showMeta && "show-meta")} key="foot">
        <CopyButton text={copyValue} />
        {audioOutEnabled && !active && copyValue && <SpeakButton text={copyValue} />}
        {onDelete && !active && <DeleteButton onConfirm={onDelete} />}
        {model && <span className="by">{model}</span>}
        {botAt && <time className="by" dateTime={botAt} title={fullTime(botAt)}>{clockTime(botAt)}</time>}
        {hasStats && (
          <>
            <button
              type="button"
              className="meta-toggle"
              aria-expanded={showMeta}
              aria-label="Message details"
              onClick={() => setShowMeta((v) => !v)}
            >
              {showMeta ? "Hide" : "Details"}
            </button>
            <span className="stats">{statLabel}</span>
          </>
        )}
      </div>,
    );
  }
  return (
    <div className={cx("msg bot", last && "last")}>
      <Jar className={jarClass} />
      <div className="mbody">{body}</div>
    </div>
  );
}
