// @vitest-environment jsdom
// Opening an Inbox item in Persona marks its current move seen on the hub and clears the left dot (#r2-inbox-feishu-dm).
// Feishu/larkx gives no read receipt, so without this call the dot could only come from connector inference and stayed
// for a DM the owner read without replying. The mark is Persona-local (`seen`, never source `read`), carries the move
// version/updated_at so a moved-on item is a hub no-op, is optimistic behind a pending overlay, and rolls back unless a
// push meanwhile proved read/seen or the item moved on.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
  class IO {
    observe() {}
    unobserve() {}
    disconnect() {}
  }
  (globalThis as { IntersectionObserver?: unknown }).IntersectionObserver ??= IO;
});

const calls = vi.hoisted(() => ({
  list: [] as { path: string; method: string; json?: unknown }[],
  items: [] as unknown[],
  failRead: false,
  oldHubRead: false,
  staleRead: false,
  deferRead: false,
  deferred: null as null | { resolve: () => void; reject: (e: unknown) => void },
}));
vi.mock("../../lib/api", async (orig) => {
  const real = await orig<typeof import("../../lib/api")>();
  return {
    ...real,
    api: async (path: string, init?: { method?: string; json?: unknown }) => {
      calls.list.push({ path, method: init?.method ?? "GET", json: init?.json });
      if (path.startsWith("/inbox?")) return { items: calls.items };
      if (path === "/mail/accounts") return { accounts: [] };
      const read = /^\/inbox\/([^/]+)\/read$/.exec(path);
      if (read && init?.method === "POST") {
        const id = decodeURIComponent(read[1]);
        const current = (calls.items as { id: string }[]).find((x) => x.id === id) ?? (calls.items as unknown[])[0];
        if (calls.oldHubRead) throw new real.ApiError(404, "not found", { code: "not_found" });
        if (calls.failRead) throw new real.ApiError(503, "hub offline", { error: "offline" });
        if (calls.staleRead) return { ...(current as object), version: "v-om_2", seen: false };
        const ok = { ...(current as object), seen: true };
        if (calls.deferRead) {
          return new Promise((resolve, reject) => {
            calls.deferred = { resolve: () => resolve(ok), reject };
          });
        }
        return ok;
      }
      return {};
    },
  };
});
vi.mock("../../lib/store", async (orig) => {
  const m = await orig<typeof import("../../lib/store")>();
  return { ...m, useStore: <T,>(sel: (s: ReturnType<typeof m.getState>) => T) => m.useStore((s) => sel({ ...s, loaded: true })) };
});
vi.mock("../../ui/atoms", async (orig) => ({
  ...(await orig<typeof import("../../ui/atoms")>()),
  toast: vi.fn(),
}));

import { applyInboxChange, getInbox, reloadInbox, resetInboxForTests, type InboxItem } from "../../lib/inbox";
import { ApiError } from "../../lib/api";
import { toast } from "../../ui/atoms";
import { Inbox } from "./Inbox";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const dm = (patch: Partial<InboxItem> = {}): InboxItem => ({
  id: "lark:oc_dm_peer:om_1", source: "lark", kind: "dm", account: "feishu", account_name: "Feishu",
  title: "Alex", where: "Alex", sender: "Alex", preview: "Can we ship on Friday?", count: 1,
  updated_at: "2026-12-11T08:00:00Z", tier: "action", version: "v-om_1",
  lark: { feed_id: "oc_dm_peer", is_group: false }, ...patch,
});

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};
const dot = () => host.querySelector(`[data-item="${dm().id}"] [data-unread-dot]`);
const readCalls = () => calls.list.filter((c) => c.path.endsWith("/read"));
const row = () => getInbox().items.find((x) => x.id === dm().id);

beforeEach(async () => {
  calls.list = [];
  calls.failRead = false;
  calls.oldHubRead = false;
  calls.staleRead = false;
  calls.deferRead = false;
  calls.deferred = null;
  calls.items = [dm()];
  resetInboxForTests();
  vi.mocked(toast).mockClear();
  vi.stubGlobal("CSS", { escape: (v: string) => v });
  Element.prototype.scrollIntoView = vi.fn();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(<Inbox onToggleSidebar={() => {}} />));
  await flush();
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("opening an Inbox item marks its move seen", () => {
  it("shows the blue dot for the unread Feishu DM, then posts /read with the move marker and clears the dot via seen (not read)", async () => {
    expect(dot()).not.toBeNull();
    expect(readCalls()).toHaveLength(0);

    act(() => root.render(<Inbox id={dm().id} onToggleSidebar={() => {}} />));
    await flush();

    expect(readCalls()).toEqual([
      { path: `/inbox/${dm().id}/read`, method: "POST", json: { version: "v-om_1", updated_at: "2026-12-11T08:00:00Z" } },
    ]);
    expect(dot()).toBeNull();
    expect(row()?.seen).toBe(true);
    // Persona opening must not set the source read evidence.
    expect(row()?.read).toBeFalsy();

    // further store updates / re-renders while open must not send a second mark
    await flush();
    expect(readCalls()).toHaveLength(1);
  });

  it("sends no read call for an item already source-read", async () => {
    calls.items = [dm({ read: true })];
    resetInboxForTests();
    act(() => root.render(null));
    act(() => root.render(<Inbox onToggleSidebar={() => {}} />));
    await flush();
    expect(dot()).toBeNull();

    act(() => root.render(<Inbox id={dm().id} onToggleSidebar={() => {}} />));
    await flush();
    expect(readCalls()).toHaveLength(0);
  });

  it("sends no read call for an item already seen for its current move", async () => {
    calls.items = [dm({ seen: true })];
    resetInboxForTests();
    act(() => root.render(null));
    act(() => root.render(<Inbox onToggleSidebar={() => {}} />));
    await flush();
    expect(dot()).toBeNull();

    act(() => root.render(<Inbox id={dm().id} onToggleSidebar={() => {}} />));
    await flush();
    expect(readCalls()).toHaveLength(0);
  });

  it("rolls the seen overlay and dot back and reports failure when the hub rejects the read", async () => {
    calls.failRead = true;
    act(() => root.render(<Inbox id={dm().id} onToggleSidebar={() => {}} />));
    await flush();

    expect(readCalls()).toHaveLength(1);
    expect(dot()).not.toBeNull();
    expect(row()?.seen).toBeFalsy();
    expect(row()?.read).toBeFalsy();
    expect(vi.mocked(toast).mock.calls.some((c) => c[1] === "error")).toBe(true);
  });

  it("keeps the local seen overlay without an error toast when the hub predates /read (404), including across a reload", async () => {
    calls.oldHubRead = true;
    act(() => root.render(<Inbox id={dm().id} onToggleSidebar={() => {}} />));
    await flush();

    expect(readCalls()).toHaveLength(1);
    expect(dot()).toBeNull();
    expect(row()?.seen).toBe(true);
    expect(vi.mocked(toast).mock.calls.some((c) => c[1] === "error")).toBe(false);

    // an older hub's list has no seen field: the session-local pin keeps the dot clear for this move
    await act(async () => { await reloadInbox(); });
    expect(dot()).toBeNull();
    expect(row()?.seen).toBe(true);
  });

  it("restores the dot when the versioned POST is a hub no-op because the item moved to a new version", async () => {
    calls.staleRead = true;
    act(() => root.render(<Inbox id={dm().id} onToggleSidebar={() => {}} />));
    await flush();

    expect(readCalls()[0]?.json).toMatchObject({ version: "v-om_1", updated_at: "2026-12-11T08:00:00Z" });
    expect(row()?.version).toBe("v-om_2");
    expect(row()?.seen).toBeFalsy();
    expect(dot()).not.toBeNull();
  });

  it("keeps the dot clear behind the pending overlay while an in-flight reload returns pre-mark data", async () => {
    calls.deferRead = true;
    act(() => root.render(<Inbox id={dm().id} onToggleSidebar={() => {}} />));
    await flush();
    expect(readCalls()).toHaveLength(1);
    expect(dot()).toBeNull();

    // the reload answer is the hub list as it was before the mark landed (no seen): the overlay must hold
    await act(async () => { await reloadInbox(); });
    expect(row()?.seen).toBe(true);
    expect(dot()).toBeNull();

    await act(async () => { calls.deferred?.resolve(); });
    await flush();
    expect(row()?.seen).toBe(true);
    expect(dot()).toBeNull();
  });

  it("does not roll the dot back when a push meanwhile reports the move source-read", async () => {
    calls.deferRead = true;
    act(() => root.render(<Inbox id={dm().id} onToggleSidebar={() => {}} />));
    await flush();
    expect(dot()).toBeNull();

    await act(async () => { applyInboxChange([dm({ read: true })], []); });
    expect(dot()).toBeNull();

    await act(async () => { calls.deferred?.reject(new ApiError(503, "hub offline", { error: "offline" })); });
    await flush();
    expect(vi.mocked(toast).mock.calls.some((c) => c[1] === "error")).toBe(true);
    expect(row()?.read).toBe(true);
    expect(dot()).toBeNull();
  });

  it("does not roll the dot back when a push meanwhile confirms seen for the same move", async () => {
    calls.deferRead = true;
    act(() => root.render(<Inbox id={dm().id} onToggleSidebar={() => {}} />));
    await flush();
    expect(dot()).toBeNull();

    await act(async () => { applyInboxChange([dm({ seen: true })], []); });
    expect(dot()).toBeNull();

    await act(async () => { calls.deferred?.reject(new ApiError(503, "hub offline", { error: "offline" })); });
    await flush();
    expect(vi.mocked(toast).mock.calls.some((c) => c[1] === "error")).toBe(true);
    expect(row()?.seen).toBe(true);
    expect(dot()).toBeNull();
  });
});
