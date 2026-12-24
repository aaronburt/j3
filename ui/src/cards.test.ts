import { describe, expect, it } from "vitest";
import type { CardField, CardJSON, ChatItem, MessageJSON } from "./api";
import { cardText, fieldText, lockCards, settleCards, stepValue } from "./cards";
import { toChatItems } from "./messages";

const field = (f: Partial<CardField>): CardField => ({ label: "x", type: "number", value: "1", min: 0, max: 10, step: 1, ...f });
const question = (c: Partial<CardJSON> = {}): CardJSON => ({ id: "c1", kind: "question", title: "Tea or coffee?", options: [{ label: "Tea" }, { label: "Coffee", detail: "Decaf" }], state: "open", ...c });
const row = (r: Partial<MessageJSON>): MessageJSON => ({ id: 0, role: "user", text: "", payload: null, tokens_in: 0, tokens_out: 0, cost_usd: 0, created_at: "", ...r });
const cards = (items: ChatItem[]) => items.flatMap((x) => (x.type === "card" ? [x.card] : []));

describe("fieldText", () => {
  it("puts a currency before the amount and other units after it", () => {
    expect(fieldText(field({ unit: "£" }), "3")).toBe("£3");
    expect(fieldText(field({ unit: "miles" }), "3")).toBe("3 miles");
    expect(fieldText(field({ type: "pick" }), "Morning")).toBe("Morning");
  });

  it("does not move a date to another day", () => {
    expect(fieldText(field({ type: "date" }), "2027-01-12")).toContain("12");
  });
});

describe("stepValue", () => {
  it("stays in range and avoids rounding noise", () => {
    expect(stepValue(field({}), "10", 1)).toBe("10");
    expect(stepValue(field({}), "0", -1)).toBe("0");
    expect(stepValue(field({ step: 0.1 }), "0.2", 1)).toBe("0.3");
  });
});

describe("a card in a chat", () => {
  const history = [
    row({ id: 1, text: "a drink" }),
    row({ id: 2, role: "assistant", payload: { tool_calls: [{ id: "c1", function: { name: "show_card", arguments: "{}" } }] } }),
    row({ id: 3, role: "tool", tool_call_id: "c1", text: "card shown", card: question({ state: "answered", answer: { card: "c1", option: 1 }, can_change: true }) }),
    row({ id: 4, text: "[Card answer] ...", card_answer: { card: "c1", option: 1 } }),
  ];

  it("takes the place of its tool call, and its answer is marked", () => {
    const items = toChatItems(history);
    expect(items.map((x) => x.type)).toEqual(["user", "card", "user"]);
    expect(items[1]).toMatchObject({ id: 2, card: { title: "Tea or coffee?" } });
    expect(items[2]).toMatchObject({ answer: { option: 1 } });
  });

  it("is settled by an answer, a message or an approved command", () => {
    const items: ChatItem[] = [{ type: "card", card: question() }];
    expect(cards(settleCards(items))[0].state).toBe("chat");
    const answered = settleCards(items, { card: "c1", option: 2 });
    expect(cards(answered)[0]).toMatchObject({ state: "answered", answer: { option: 2 }, can_change: true });
    expect(cards(lockCards(answered))[0].can_change).toBe(false);
    expect(cards(settleCards(answered))[0]).toMatchObject({ state: "answered", can_change: false });
  });

  it("copies as text", () => {
    expect(cardText(question())).toBe("Tea or coffee?\n- Tea\n- Coffee: Decaf");
  });
});
