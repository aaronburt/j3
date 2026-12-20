/** {{secret:NAME}} placeholders behave as single, undeletable-by-character blocks in the composer. */
const TOKEN = /\{\{secret:[A-Za-z][A-Za-z0-9_]{0,63}\}\}/g;

export type Range = { start: number; end: number };

export function tokenRanges(text: string): Range[] {
  return [...text.matchAll(TOKEN)].map((m) => ({ start: m.index, end: m.index + m[0].length }));
}

/** Splits text into plain and token segments, in order. */
export function splitTokens(text: string): { text: string; token: boolean }[] {
  const out: { text: string; token: boolean }[] = [];
  let at = 0;
  for (const r of tokenRanges(text)) {
    if (r.start > at) out.push({ text: text.slice(at, r.start), token: false });
    out.push({ text: text.slice(r.start, r.end), token: true });
    at = r.end;
  }
  if (at < text.length) out.push({ text: text.slice(at), token: false });
  return out;
}

/**
 * Re-applies an edit (old -> next) so that tokens are never split: an edit that
 * touches part of a token removes the whole token, and text typed inside a
 * token lands after it. Returns the text to keep and where the caret goes.
 */
export function protectTokens(old: string, next: string): { text: string; caret: number } {
  let a = 0;
  const max = Math.min(old.length, next.length);
  while (a < max && old[a] === next[a]) a++;
  let b = old.length;
  let c = next.length;
  while (b > a && c > a && old[b - 1] === next[c - 1]) {
    b--;
    c--;
  }
  const inserted = next.slice(a, c);
  const tokens = tokenRanges(old);
  if (a === b) {
    const inside = tokens.find((t) => t.start < a && a < t.end);
    if (inside) {
      a = b = inside.end;
    }
    return { text: old.slice(0, a) + inserted + old.slice(b), caret: a + inserted.length };
  }
  for (let changed = true; changed; ) {
    changed = false;
    for (const t of tokens) {
      if (t.start < b && t.end > a && (t.start < a || t.end > b)) {
        a = Math.min(a, t.start);
        b = Math.max(b, t.end);
        changed = true;
      }
    }
  }
  return { text: old.slice(0, a) + inserted + old.slice(b), caret: a + inserted.length };
}

/** Moves a caret that sits inside a token to the nearer edge. */
export function snapCaret(text: string, pos: number): number {
  for (const t of tokenRanges(text)) {
    if (t.start < pos && pos < t.end) return pos - t.start < t.end - pos ? t.start : t.end;
  }
  return pos;
}
