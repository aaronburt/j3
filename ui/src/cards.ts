import type { CardAnswer, CardField, CardJSON, ChatItem } from "./api";

export const isAsking = (card: CardJSON) => card.kind === "question" || card.kind === "form";

/** A field's value as it reads on a card: "£1,200", "3 rooms" or "12 Jan 2027". */
export function fieldText(field: CardField, value: string): string {
  if (field.type === "date") {
    const day = new Date(`${value}T00:00:00`);
    return Number.isNaN(day.getTime()) ? value : day.toLocaleDateString([], { day: "numeric", month: "short", year: "numeric" });
  }
  if (field.type === "pick") return value;
  const amount = Number(value).toLocaleString();
  if (!field.unit) return amount;
  return /^\p{Sc}$/u.test(field.unit) ? `${field.unit}${amount}` : `${amount} ${field.unit}`;
}

/** The next value of a number field, kept in its range and clear of rounding noise. */
export function stepValue(field: CardField, value: string, by: 1 | -1): string {
  const next = Math.min(field.max, Math.max(field.min, Number(value) + by * field.step));
  return String(Number(next.toFixed(6)));
}

/** The card as plain text, for copying and reading aloud. */
export function cardText(card: CardJSON): string {
  return [
    card.title,
    card.detail,
    ...(card.options ?? []).map((o) => (o.detail ? `- ${o.label}: ${o.detail}` : `- ${o.label}`)),
    ...(card.fields ?? []).map((f, i) => `- ${f.label}: ${fieldText(f, card.answer?.values?.[i] ?? f.value)}`),
    card.warning && `Check first: ${card.warning}`,
    ...(card.sections ?? []).map((s) => `${s.heading}\n${s.text}`),
  ]
    .filter(Boolean)
    .join("\n\n")
    .replace(/\n\n- /g, "\n- ");
}

export function answerCard(card: CardJSON, answer: CardAnswer): CardJSON {
  return { ...card, state: "answered", answer, can_change: true };
}

/**
 * Settles the cards of a chat when the user sends something: the card it
 * answers, if any, takes the answer, and any other can no longer be answered.
 */
export function settleCards(items: ChatItem[], answer?: CardAnswer): ChatItem[] {
  return items.map((item) => {
    if (item.type !== "card") return item;
    if (answer && item.card.id === answer.card) return { ...item, card: answerCard(item.card, answer) };
    if (item.card.state === "open") return { ...item, card: { ...item.card, state: "chat" } };
    return lockCard(item);
  });
}

function lockCard(item: Extract<ChatItem, { type: "card" }>): ChatItem {
  return item.card.can_change ? { ...item, card: { ...item.card, can_change: false } } : item;
}

/** An approved command may already have acted on an answer, so it can no longer be changed. */
export function lockCards(items: ChatItem[]): ChatItem[] {
  return items.map((item) => (item.type === "card" ? lockCard(item) : item));
}
