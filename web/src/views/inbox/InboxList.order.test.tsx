// @vitest-environment jsdom
// Owner ordering 3.3: the Inbox opens on ONE chronological list of every open item sorted by updated_at desc, not the
// tier sections; a status change re-sorts by the same key; Done stays ordered by done_at desc. The tier choices keep
// their titled sections for explicit filtering.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});

const hub = vi.hoisted(() => ({ items: [] as unknown[] }));
vi.mock("../../lib/api", async (orig) => ({
  ...(await orig<typeof import("../../lib/api")>()),
  api: (path: string) => {
    if (path === "/mail/accounts") return Promise.resolve({ accounts: [] });
    if (path.startsWith("/inbox?")) return Promise.resolve({ items: hub.items });
    return Promise.resolve({});
  },
}));
vi.mock("../../lib/store", async (orig) => {
  const m = await orig<typeof import("../../lib/store")>();
  return { ...m, useStore: <T,>(sel: (s: ReturnType<typeof m.getState>) => T) => m.useStore((s) => sel({ ...s, loaded: true, interactions: [] as never })) };
});

import { InboxList } from "./InboxList";
import { t } from "../../i18n";
import { replaceItem, resetInboxForTests, type InboxItem } from "../../lib/inbox";
import { resetMailForTests } from "../../lib/mail";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const at = (minutes: number) => new Date(Date.UTC(2026, 10, 11, 9, 0) - minutes * 60_000).toISOString();
const item = (id: string, patch: Partial<InboxItem> = {}): InboxItem => ({
  id, source: "lark", kind: "group", account: "feishu", account_name: "Lark", title: id, preview: "text", count: 1,
  updated_at: at(30), tier: "action", version: `v-${id}`, lark: { feed_id: id, is_group: true }, ...patch,
});

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};
const rowIds = (scope: ParentNode = host) => [...scope.querySelectorAll<HTMLElement>("[data-item]")].map((r) => r.getAttribute("data-item"));
const chosen = () => host.querySelector<HTMLButtonElement>('[data-bar-choice][aria-checked="true"]')?.dataset.barChoice;
const pick = (id: string) => act(() => host.querySelector<HTMLButtonElement>(`[data-bar-choice="${id}"]`)!.click());

beforeEach(() => {
  hub.items = [
    item("a-action-old", { tier: "action", updated_at: at(40) }),
    item("b-fyi-new", { tier: "fyi", updated_at: at(4) }),
    item("c-noise-mid", { tier: "noise", updated_at: at(20) }),
    item("d-working-newest", { status: "working", updated_at: at(1) }),
    item("e-action-mid", { tier: "action", updated_at: at(12) }),
  ];
  localStorage.clear();
  resetInboxForTests();
  resetMailForTests();
  vi.stubGlobal("CSS", { escape: (v: string) => v });
  Element.prototype.scrollIntoView = vi.fn();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("Inbox default ordering (3.3 + ui-fix1)", () => {
  it("opens on All as one chronological stream without noise, with noise in a folded Collapsed section after it", async () => {
    act(() => root.render(<InboxList />));
    await flush();

    expect(chosen()).toBe("all");
    expect(host.querySelector("[data-inbox-open-list]")).not.toBeNull();
    expect(host.querySelector('[data-section="action"]')).toBeNull();
    expect(host.querySelector('[data-section="working"]')).toBeNull();
    expect(host.querySelector('[data-section="fyi"]')).toBeNull();
    // ui-fix1: the noise tier is no longer in the stream; it renders as the folded "Collapsed" section after it.
    const noiseSection = host.querySelector<HTMLElement>('[data-section="noise"]')!;
    expect(noiseSection).not.toBeNull();
    const noiseToggle = noiseSection.querySelector<HTMLButtonElement>("button[aria-expanded]")!;
    expect(noiseToggle.getAttribute("aria-expanded")).toBe("false");
    // web tests run in zh-Hans; assert the localized tier title rather than a fixed English literal
    expect(noiseSection.textContent).toContain(t("lib-inbox.tier_noise"));
    // the noise row is held in the folded section, not in the open stream
    expect(rowIds(host.querySelector("[data-inbox-open-list]")!)).toEqual([
      "d-working-newest", "b-fyi-new", "e-action-mid", "a-action-old",
    ]);
    expect(rowIds(noiseSection)).toEqual(["c-noise-mid"]);
    // the Collapsed section follows the stream in document order
    expect(host.querySelector("[data-inbox-open-list]")!.compareDocumentPosition(noiseSection) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0);
  });

  it("expands the Collapsed section on its heading and folds it again", async () => {
    act(() => root.render(<InboxList />));
    await flush();
    const section = host.querySelector<HTMLElement>('[data-section="noise"]')!;
    const toggle = section.querySelector<HTMLButtonElement>("button[aria-expanded]")!;
    expect(toggle.getAttribute("aria-expanded")).toBe("false");

    await act(async () => toggle.click());
    await flush();
    expect(toggle.getAttribute("aria-expanded")).toBe("true");

    await act(async () => toggle.click());
    await flush();
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
  });

  it("re-sorts the same stream when a status change moves an item and bumps updated_at", async () => {
    act(() => root.render(<InboxList />));
    await flush();
    const stream = () => host.querySelector<HTMLElement>("[data-inbox-open-list]")!;
    expect(rowIds(stream())).toEqual(["d-working-newest", "b-fyi-new", "e-action-mid", "a-action-old"]);

    // The oldest action item gets a reply and becomes In progress with a fresh updated_at.
    await act(async () => replaceItem({
      ...item("a-action-old"), status: "working", tier: "working", updated_at: at(0),
    }));
    await flush();

    expect(rowIds(stream())).toEqual(["a-action-old", "d-working-newest", "b-fyi-new", "e-action-mid"]);
    // the noise item stays in its own section regardless of the stream re-sort
    expect(rowIds(host.querySelector('[data-section="noise"]')!)).toEqual(["c-noise-mid"]);
  });

  it("keeps explicit tier choices as their own sections", async () => {
    act(() => root.render(<InboxList />));
    await flush();
    pick("fyi");
    await flush();

    expect(chosen()).toBe("fyi");
    expect(host.querySelector("[data-inbox-open-list]")).toBeNull();
    expect(host.querySelector('[data-section="fyi"]')).not.toBeNull();
    expect(rowIds()).toEqual(["b-fyi-new"]);
  });

  it("orders Done by done_at desc when Done is chosen", async () => {
    hub.items = [
      ...hub.items,
      item("done-old", { done_at: at(40), done_by: "user" }),
      item("done-new", { done_at: at(2), done_by: "user" }),
    ];
    act(() => root.render(<InboxList />));
    await flush();
    pick("done");
    await flush();

    expect(chosen()).toBe("done");
    const doneRows = [...host.querySelectorAll<HTMLElement>('[data-section="done"] [data-item]')].map((r) => r.getAttribute("data-item"));
    expect(doneRows).toEqual(["done-new", "done-old"]);
  });
});
