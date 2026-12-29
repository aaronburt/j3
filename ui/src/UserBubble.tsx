import { isAudioAttachment, isImageAttachment, uploadPreviewURL, type AttachmentJSON } from "./api";
import { Icon } from "./icons";
import { splitUserMessage } from "./messages";
import { clockTime, fullTime } from "./time";
import { DeleteButton } from "./DeleteButton";

export function UserBubble({ text, at, attachments, onDelete }: { text: string; at?: string; attachments?: AttachmentJSON[]; onDelete?: () => void }) {
  const { display, notes } = splitUserMessage(text);
  const shownText = display || (notes.length > 0 || (attachments?.length ?? 0) > 0 ? "" : text);
  return (
    <div className="msg user">
      <div className="bubble flex flex-col gap-2">
        {attachments && attachments.length > 0 && (
          <div className="flex flex-wrap gap-2">
            {attachments.map((att) => {
              const url = uploadPreviewURL(att.path);
              if (isImageAttachment(att) && url) {
                return (
                  <a
                    key={att.path}
                    href={url}
                    target="_blank"
                    rel="noreferrer"
                    title={att.name}
                    className="block overflow-hidden rounded-lg border border-black/10"
                  >
                    <img src={url} alt={att.name} className="max-h-48 max-w-[260px] object-cover" />
                  </a>
                );
              }
              if (isAudioAttachment(att) && url) {
                return (
                  <div key={att.path} className="flex flex-col gap-1">
                    <span className="text-[11px] opacity-75">{att.name}</span>
                    <audio controls preload="metadata" src={url} className="h-8 max-w-[260px]" />
                  </div>
                );
              }
              return (
                <span key={att.path} className="inline-flex items-center gap-1 rounded bg-black/10 px-2 py-0.5 text-xs">
                  <Icon name="attach" size={12} />
                  {att.name}
                </span>
              );
            })}
          </div>
        )}
        {shownText && <div>{shownText}</div>}
        {notes.length > 0 && (
          <details className="text-xs opacity-80">
            <summary className="cursor-pointer select-none">
              {notes.length === 1 ? `Media context (${notes[0].kind})` : `Media context (${notes.length})`}
            </summary>
            <div className="mt-1 flex flex-col gap-1.5 whitespace-pre-wrap rounded bg-black/10 p-2 font-mono text-[11px]">
              {notes.map((n, idx) => (
                <div key={idx}>
                  <div className="font-bold opacity-75">{n.source || n.kind}</div>
                  <div>{n.text}</div>
                </div>
              ))}
            </div>
          </details>
        )}
      </div>
      {(onDelete || at) && (
        <div className="user-actions">
          {at && <time className="user-time" dateTime={at} title={fullTime(at)}>{clockTime(at)}</time>}
          {onDelete && <DeleteButton onConfirm={onDelete} />}
        </div>
      )}
    </div>
  );
}
