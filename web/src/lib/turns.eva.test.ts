// The exchange of a message that carried eva's background memory (Item.eva) has it for its reply's "eva · N".
import { describe, expect, it } from "vitest";
import { chatLines, segments } from "./turns";
import type { Item } from "./types";

const items: Item[] = [
  { id: "u1#0", seq: 1, role: "user", kind: "text", text: "what about 72538703", eva: { items: 4, tokens: 812 } },
  { id: "a1#0", seq: 2, role: "assistant", kind: "text", text: "It is at 100%." },
  { id: "u2#0", seq: 3, role: "user", kind: "text", text: "thanks" },
  { id: "a2#0", seq: 4, role: "assistant", kind: "text", text: "You're welcome." },
];

describe("eva on an exchange", () => {
  it("is the exchange's whose message carried it, and only that one's", () => {
    const segs = segments(items);
    expect(segs[0].eva).toEqual({ items: 4, tokens: 812 });
    expect(segs[1].eva).toBeUndefined();
    const lines = chatLines(items);
    const shown = lines.flatMap((l) => (l.kind === "segment" ? [l.seg.eva] : []));
    expect(shown).toEqual([{ items: 4, tokens: 812 }, undefined]);
  });

  it("an empty block counts for nothing", () => {
    expect(segments([{ ...items[0], eva: { items: 0, tokens: 0 } }, items[1]])[0].eva).toBeUndefined();
  });
});
