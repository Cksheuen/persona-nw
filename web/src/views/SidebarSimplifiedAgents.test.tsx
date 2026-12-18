// @vitest-environment jsdom
// The simplified sidebar Agents block (task-sidebar.md, 2026-12-11): the title row keeps only the fold/title button, the
// pinned quick chip and the +; the old ⋯ list menu and the sort button are gone from it. The list defaults to one
// chronological chat list fixed to newest updated-at first, whatever the hub's or this browser's stored sort says.
// The grouped/paged paths stay in the source and are covered with persona.agentChatList="0" elsewhere.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
import { initI18n, t } from "../i18n";
import { setToken } from "../lib/api";
import { seedAgentsDisplay } from "../lib/agents-display";
import { getState, reset } from "../lib/store";
import type { Machine, Session } from "../lib/types";
import { Sidebar } from "./shell/navigation/Sidebar";
import { chatListParts } from "./agents/AgentFilterEntry";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

beforeAll(async () => {
  await Promise.all([chatListParts.load(), initI18n("en")]);
});

const machines: Machine[] = [{ id: "mac", name: "Work Mac", online: true }];
const agent = (id: string, title: string, at: string, extra: Partial<Session> = {}): Session => ({
  machine_id: "mac", session_id: id, title, cwd: `/code/${id}`, status: "idle", state: "idle", updated_at: at, ...extra,
});
const sessions: Session[] = [
  agent("old", "Old work", "2026-01-01T01:00:00Z"),
  agent("mid", "Middle work", "2026-02-01T01:00:00Z"),
  agent("new", "Newest work", "2026-03-01T01:00:00Z"),
  agent("pinned", "Pinned work", "2026-01-15T01:00:00Z"),
];

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 10; i++) await act(async () => { await Promise.resolve(); });
};

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  reset();
  setToken("simplified-agents-fixture");
  seedAgentsDisplay({ show_botmux: true, configured: true, sort_by_activity: false });
  vi.stubGlobal("fetch", vi.fn((url: string) => {
    if (String(url).includes("/pins")) return Promise.resolve(new Response(JSON.stringify({ spaces: [], sessions: ["mac/pinned"] })));
    return Promise.resolve(new Response("{}"));
  }));
  Object.assign(getState(), {
    loaded: true,
    machines,
    sessions: { mac: sessions },
    pins: { spaces: [], sessions: ["mac/pinned"] },
    todosLoaded: true,
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  vi.unstubAllGlobals();
});

const block = () => host.querySelector<HTMLElement>("[data-sidebar-agents]")!;
const render = async () => {
  await act(async () => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
  await flush();
};

describe("the simplified Agents header", () => {
  it("keeps the title fold, the pinned quick chip and +, and drops the ⋯, sort and machine tabs", async () => {
    await render();
    const controls = block().querySelector<HTMLElement>("[data-sidebar-agents-controls]")!;
    // the title itself is the fold button
    const title = controls.querySelector("button[aria-expanded]")!;
    expect(title.textContent).toContain("Agents");
    expect(title.getAttribute("aria-expanded")).toBe("true");
    // the retained controls
    expect(controls.querySelector("[data-pinned-quick]")).not.toBeNull();
    expect(controls.querySelector(`button[aria-label="${t("sidebar.new_agent")}"]`)).not.toBeNull();
    // the removed chrome
    expect(controls.querySelector('[data-testid="agents-list-menu"]')).toBeNull();
    expect(controls.querySelector("[data-sidebar-sort-btn]")).toBeNull();
    expect(block().querySelector("[data-machine-tabs]")).toBeNull();
    // and the header never grew a Filter bar of its own
    expect(block().querySelector('[data-testid="agent-dimension-filter-bar"]')).toBeNull();
  });

  it("does not render the machine tab strip even when the stored grouping and tab say machine", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    localStorage.setItem("persona.agentMachineTab", "mac");
    await render();
    expect(block().querySelector("[data-machine-tabs]")).toBeNull();
    // every Agent is still in the one list
    const ids = [...block().querySelectorAll<HTMLElement>('[data-testid="agent-chatlist-row"]')].map((r) => r.dataset.sessionId);
    expect(ids).toEqual(expect.arrayContaining(["old", "mid", "new", "pinned"]));
  });
});

describe("the default chat list order", () => {
  it("lists unpinned Agents newest updated-at first, ignoring the stored priority sort and the hub activity switch", async () => {
    // the old per-browser sort key asks for priority; the hub display setting asks for structural order too
    localStorage.setItem("persona.agentSort", "priority");
    seedAgentsDisplay({ show_botmux: true, configured: true, sort_by_activity: false });
    await render();
    const section = block().querySelector<HTMLElement>('[data-testid="agent-chatlist-section"]')!;
    expect(section).not.toBeNull();
    const ids = [...section.querySelectorAll<HTMLElement>('[data-testid="agent-chatlist-row"]')].map((r) => r.dataset.sessionId);
    expect(ids).toEqual(["new", "mid", "old"]);
    // the pinned Agent is separate and marked pinned, not interleaved by time
    const pinnedRows = [...block().querySelectorAll<HTMLElement>('[data-testid="agent-chatlist-row"][data-pinned="true"]')].map((r) => r.dataset.sessionId);
    expect(pinnedRows).toEqual(["pinned"]);
  });

  it("ties equal updates by id so the order is stable", async () => {
    Object.assign(getState(), {
      sessions: { mac: [agent("zeta", "Zeta", "2026-03-01T01:00:00Z"), agent("alpha", "Alpha", "2026-03-01T01:00:00Z")] },
      pins: { spaces: [], sessions: [] },
    });
    await render();
    const ids = [...block().querySelectorAll<HTMLElement>('[data-testid="agent-chatlist-section"] [data-testid="agent-chatlist-row"]')].map((r) => r.dataset.sessionId);
    expect(ids).toEqual(["alpha", "zeta"]);
  });
});

describe("the default chat list paging (ui-fix1)", () => {
  const many = Array.from({ length: 41 }, (_, i) =>
    agent(`a${String(i).padStart(2, "0")}`, `Agent ${i}`, new Date(Date.UTC(2026, 0, 1 + i)).toISOString()));
  const section = () => block().querySelector<HTMLElement>('[data-testid="agent-chatlist-section"]')!;
  const rowIds = () => [...section().querySelectorAll<HTMLElement>('[data-testid="agent-chatlist-row"]')].map((r) => r.dataset.sessionId);
  const moreButton = (label: string) =>
    [...section().querySelectorAll("button")].find((b) => b.textContent === label) as HTMLButtonElement | undefined;

  it("opens on 20 rows, adds 20 per Show more, and Show less returns to the first page", async () => {
    Object.assign(getState(), { sessions: { mac: many }, pins: { spaces: [], sessions: [] } });
    await render();

    // newest first: a40 (Jan 1 + 40 days) leads; only the first page is drawn
    expect(rowIds()).toHaveLength(20);
    expect(rowIds()[0]).toBe("a40");
    expect(rowIds()[19]).toBe("a21");
    expect(moreButton(t("sidebar.show_more", { count: 20 }))).not.toBeUndefined();
    expect(moreButton(t("sidebar.show_less"))).toBeUndefined();

    await act(async () => moreButton(t("sidebar.show_more", { count: 20 }))!.click());
    await flush();
    expect(rowIds()).toHaveLength(40);
    expect(rowIds()[39]).toBe("a01");
    // one row remains, so the next page offers one more and Show less is available
    expect(moreButton(t("sidebar.show_more", { count: 1 }))).not.toBeUndefined();
    expect(moreButton(t("sidebar.show_less"))).not.toBeUndefined();

    await act(async () => moreButton(t("sidebar.show_less"))!.click());
    await flush();
    expect(rowIds()).toHaveLength(20);
    expect(rowIds()[0]).toBe("a40");
    expect(moreButton(t("sidebar.show_less"))).toBeUndefined();
    expect(moreButton(t("sidebar.show_more", { count: 20 }))).not.toBeUndefined();
  });

  it("does not page when the list fits one page", async () => {
    Object.assign(getState(), { sessions: { mac: many.slice(0, 20) }, pins: { spaces: [], sessions: [] } });
    await render();
    expect(rowIds()).toHaveLength(20);
    expect(moreButton(t("sidebar.show_more", { count: 20 }))).toBeUndefined();
    expect(moreButton(t("sidebar.show_less"))).toBeUndefined();
  });
});
