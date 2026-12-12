// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { shortenBareLinks, shortLinkLabel } from "./short-links";

describe("short links", () => {
  it("labels a long address by its host and last path segment", () => {
    expect(shortLinkLabel("https://www.example.com/a/b/report?x=1")).toBe("example.com/…/report");
    expect(shortLinkLabel("https://example.com/report")).toBe("example.com/report");
    expect(shortLinkLabel("https://example.com/")).toBe("example.com");
    expect(shortLinkLabel("https://example.com/runs/agy-11111111-2222-3333-4444-555555555555")).toBe("example.com/…/agy-11111111-2222-3333-…");
  });

  it("links bare web addresses outside code and leaves Persona pages, links and code alone", () => {
    const own = `${location.origin}/todos?id=todo_example`;
    const md = "See https://example.com/a/b/run-42. And [named](https://example.com/x) `https://example.com/code` " + own;
    expect(shortenBareLinks(md)).toBe(
      "See [example.com/…/run-42](<https://example.com/a/b/run-42>). And [named](https://example.com/x) `https://example.com/code` " + own);
  });
});
