import { useState, type FormEvent, type ReactNode } from "react";
import type { CardAnswer, CardField, CardJSON } from "./api";
import { fieldText, stepValue } from "./cards";
import { Icon } from "./icons";
import { cx } from "./ui";

type Props = {
  card: CardJSON;
  /** Sends the answer. False means it could not be sent, so the card stays open. */
  onAnswer: (answer: CardAnswer, change: boolean) => boolean;
  /** Drawn as a goal's open question, on the goal's own page. */
  goal?: boolean;
};

/** One of Jammy's fixed cards. It holds the model's text only, never its markup. */
export function ReplyCard({ card, onAnswer, goal }: Props) {
  const [changing, setChanging] = useState(false);
  if (card.kind === "summary") return <Summary card={card} />;
  const answer = (given: Omit<CardAnswer, "card">) => {
    if (onAnswer({ card: card.id, ...given }, card.state === "answered")) setChanging(false);
  };
  if (card.state === "open" || (changing && card.can_change)) {
    const cancel = changing ? () => setChanging(false) : undefined;
    return (
      <section className={cx("reply-card", goal && "on-goal")} aria-label={card.title}>
        {goal && <b className="rc-goal">Jammy needs your answer</b>}
        <div className="rc-title">{card.title}</div>
        {card.detail && <p className="rc-detail">{card.detail}</p>}
        {card.kind === "question" ? <Question card={card} onAnswer={answer} onCancel={cancel} /> : <Form card={card} onAnswer={answer} onCancel={cancel} />}
      </section>
    );
  }
  return <Answered card={card} goal={goal} onChange={card.can_change ? () => setChanging(true) : undefined} />;
}

type AskProps = { card: CardJSON; onAnswer: (given: Omit<CardAnswer, "card">) => void; onCancel?: () => void };

function Question({ card, onAnswer, onCancel }: AskProps) {
  const [own, setOwn] = useState(card.answer?.text ?? "");
  const send = (e: FormEvent) => {
    e.preventDefault();
    if (own.trim()) onAnswer({ text: own.trim() });
  };
  return (
    <>
      <div className="rc-options">
        {(card.options ?? []).map((o, i) => (
          <button key={o.label} type="button" onClick={() => onAnswer({ option: i + 1 })}>
            <b>{o.label}</b>
            {o.detail && <span>{o.detail}</span>}
          </button>
        ))}
      </div>
      <form className="rc-own" onSubmit={send}>
        <input value={own} onChange={(e) => setOwn(e.target.value)} maxLength={4000} placeholder="Or type your own answer" aria-label="Your own answer" />
        {own.trim() && (
          <button type="submit" className="rc-send" aria-label="Send your answer">
            <Icon name="arrowUp" size={20} />
          </button>
        )}
        {onCancel && <Cancel onClick={onCancel} />}
      </form>
    </>
  );
}

function Form({ card, onAnswer, onCancel }: AskProps) {
  const fields = card.fields ?? [];
  const [values, setValues] = useState(() => card.answer?.values ?? fields.map((f) => f.value));
  const send = (e: FormEvent) => {
    e.preventDefault();
    onAnswer({ values });
  };
  return (
    <form className="rc-form" onSubmit={send}>
      <div className="rc-fields">
        {fields.map((f, i) => (
          <Field key={i} field={f} value={values[i]} onChange={(v) => setValues((all) => all.map((old, j) => (j === i ? v : old)))} />
        ))}
      </div>
      <div className="rc-foot">
        <span>{card.answer ? "These are your last answers." : "The answers shown are my guesses."}</span>
        {onCancel && <Cancel onClick={onCancel} />}
        <button type="submit" className="pbtn primary">
          Send answers
        </button>
      </div>
    </form>
  );
}

function Cancel({ onClick }: { onClick: () => void }) {
  return (
    <button type="button" className="rc-link" onClick={onClick}>
      Cancel
    </button>
  );
}

function Field({ field, value, onChange }: { field: CardField; value: string; onChange: (v: string) => void }) {
  if (field.type === "date") {
    return (
      <label className="rc-field">
        <span>{field.label}</span>
        <input type="date" required value={value} onChange={(e) => onChange(e.target.value)} />
      </label>
    );
  }
  if (field.type === "slider") {
    return (
      <label className="rc-field">
        <span className="rc-range">
          <span>{field.label}</span>
          <output>{fieldText(field, value)}</output>
        </span>
        <input type="range" min={field.min} max={field.max} step={field.step} value={value} aria-valuetext={fieldText(field, value)} onChange={(e) => onChange(e.target.value)} />
      </label>
    );
  }
  if (field.type === "number") {
    return (
      <div className="rc-field" role="group" aria-label={field.label}>
        <span>{field.label}</span>
        <div className="rc-steps">
          <button type="button" aria-label="Fewer" disabled={Number(value) <= field.min} onClick={() => onChange(stepValue(field, value, -1))}>
            −
          </button>
          <output>{fieldText(field, value)}</output>
          <button type="button" aria-label="More" disabled={Number(value) >= field.max} onClick={() => onChange(stepValue(field, value, 1))}>
            +
          </button>
        </div>
      </div>
    );
  }
  return (
    <div className="rc-field" role="group" aria-label={field.label}>
      <span>{field.label}</span>
      <div className="rc-choices">
        {(field.choices ?? []).map((c) => (
          <button key={c} type="button" aria-pressed={c === value} onClick={() => onChange(c)}>
            {c}
          </button>
        ))}
      </div>
    </div>
  );
}

function Answered({ card, goal, onChange }: { card: CardJSON; goal?: boolean; onChange?: () => void }) {
  const { answer } = card;
  let what: ReactNode;
  if (card.state !== "answered" || !answer) {
    what = <div className="rc-elsewhere">{card.state === "closed" ? "Replaced by a newer question" : "Answered in the chat"}</div>;
  } else if (answer.values) {
    what = (
      <dl className="rc-answers">
        {(card.fields ?? []).map((f, i) => (
          <div key={i}>
            <dt>{f.label}</dt>
            <dd>{fieldText(f, answer.values?.[i] ?? "")}</dd>
          </div>
        ))}
      </dl>
    );
  } else {
    what = (
      <div className="rc-answer">
        <Icon name="check" size={18} />
        <span>
          <i>{answer.text ? "You wrote" : "You picked"}</i> {answer.text || card.options?.[(answer.option ?? 0) - 1]?.label}
        </span>
      </div>
    );
  }
  return (
    <section className={cx("reply-card settled", goal && "on-goal")} aria-label={card.title}>
      <div className="rc-asked">
        <span>{card.title}</span>
        {onChange && (
          <button type="button" className="rc-link" onClick={onChange}>
            Change
          </button>
        )}
      </div>
      {what}
      {goal && <p className="rc-note">Jammy is carrying on with the goal now.</p>}
    </section>
  );
}

function Summary({ card }: { card: CardJSON }) {
  const [open, setOpen] = useState(false);
  const sections = card.sections ?? [];
  return (
    <section className="reply-card summary" aria-label={card.title}>
      <div className="rc-title">{card.title}</div>
      {card.detail && <p>{card.detail}</p>}
      {card.warning && (
        <p className="rc-warning">
          <b>Check first:</b> {card.warning}
        </p>
      )}
      {open && (
        <div className="rc-sections">
          {sections.map((s, i) => (
            <div key={i}>
              <h3>{s.heading}</h3>
              <p>{s.text}</p>
            </div>
          ))}
        </div>
      )}
      {sections.length > 0 && (
        <button type="button" className="rc-link rc-more" aria-expanded={open} onClick={() => setOpen((v) => !v)}>
          {open ? "Show less" : "Show more"}
          <Icon name="chevron" size={16} />
        </button>
      )}
    </section>
  );
}
