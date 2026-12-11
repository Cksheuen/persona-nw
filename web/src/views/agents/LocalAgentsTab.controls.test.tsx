// @vitest-environment jsdom
// task-sidebar.md (2026-12-11): the simplified SIDEBAR Agents title row lost the quick sort button and the ⋯ list
// menu, but the full Agents page (views/agents/LocalAgentsTab) keeps every control and must keep working. These tests
// pin that surface: both buttons render there, and the ⋯ sort radios keep the #14398 / #18750 hub-settings writes.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
import { t } from "../../i18n";
import { resetAgentsDisplay } from "../../lib/agents-display";
import { resetAgentListFilters } from "../../lib/agent-list-filters";
import { refresh, reset } from "../../lib/store";
import type { Session } from "../../lib/types";
import type { GoFn, RegFn } from "../SidebarParts";
import { LocalAgentsTab } from "./LocalAgentsTab";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const json = (body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } }));
const flush = async () => { for (let i = 0; i < 10; i++) await act(async () => { await Promise.resolve(); }); };

const sessions: Session[] = [{ machine_id: "mac", session_id: "a", title: "旧会话", cwd: "/code/a", status: "idle", state: "idle", updated_at: "2026-01-01T01:00:00Z" }];

let host: HTMLDivElement;
let root: Root;
const go: GoFn = () => () => {};
const reg: RegFn = () => () => {};
const tab = () => (
  <LocalAgentsTab
    reg={reg}
    hover={() => {}}
    activeKey=""
    go={go}
    onNewAgent={() => {}}
    localOnly={{ includeDispatched: true, onToggleIncludeDispatched: () => {}, dispatchedKeys: new Set() }}
    hubUnreachable={false}
  />
);
const menuRow = (label: string) => [...document.querySelectorAll<HTMLElement>('[role^="menuitem"]')].find((el) => el.textContent?.includes(label));
const radio = (label: string) => menuRow(label)?.getAttribute("aria-checked") === "true";

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  reset();
  resetAgentsDisplay();
  resetAgentListFilters();
  history.replaceState(null, "", "/agents");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetAgentsDisplay();
  resetAgentListFilters();
  vi.unstubAllGlobals();
});

describe("the full Agents page keeps its controls", () => {
  it("renders the quick sort button and the ⋯ menu with the Filter and sort rows", async () => {
    vi.stubGlobal("fetch", vi.fn((url: string) => {
      const path = new URL(url, "http://x").pathname;
      if (path === "/api/v1/agents/display-settings") return json({ show_botmux: true, configured: true, sort_by_activity: false });
      return json(path === "/api/v1/sessions" ? { sessions } : { machines: [{ id: "mac", name: "工作电脑", online: true }] });
    }));
    await act(async () => { await refresh(); });
    act(() => root.render(tab()));
    await flush();
    expect(host.querySelector("[data-sidebar-sort-btn]")).not.toBeNull();
    const menu = host.querySelector<HTMLButtonElement>('[data-testid="agents-list-menu"]')!;
    expect(menu).not.toBeNull();
    await act(async () => { menu.click(); });
    await flush();
    expect(menuRow(t("lib-agent-filter.filter"))).toBeDefined();
    expect(menuRow(t("sidebar.sort_priority"))).toBeDefined();
    expect(menuRow(t("sidebar.sort_updated"))).toBeDefined();
  });
});

describe("the ⋯ menu's activity sort (#14398) on the full page", () => {
  const hub = (settings: { sort_by_activity?: boolean; show_filter?: boolean; sort?: string; grouping?: string }) => vi.fn((url: string, init?: RequestInit) => {
    const path = new URL(url, "http://x").pathname;
    if (path === "/api/v1/agents/display-settings") return json({ show_botmux: true, configured: true, ...settings, ...(init?.body ? JSON.parse(String(init.body)) : {}) });
    return json(path === "/api/v1/sessions" ? { sessions } : { machines: [{ id: "mac", name: "工作电脑", online: true }] });
  });
  const setup = async (fetched: ReturnType<typeof vi.fn>) => {
    vi.stubGlobal("fetch", fetched);
    await act(async () => { await refresh(); });
    act(() => root.render(tab()));
    await flush();
  };
  const openMenu = async () => {
    const button = host.querySelector<HTMLButtonElement>('button[aria-label="Agent 列表选项"]')!;
    await act(async () => button.click());
    await flush();
  };
  const puts = (fetched: ReturnType<typeof vi.fn>) => fetched.mock.calls.filter(([, init]) => (init as RequestInit | undefined)?.method === "PUT");
  const lastPut = (fetched: ReturnType<typeof vi.fn>) => JSON.parse(String((puts(fetched).at(-1)?.[1] as RequestInit).body));

  it("offers the orders without the removed Filter lock, checked as they are, and writes the hub setting on a click", async () => {
    const fetched = hub({ sort_by_activity: false, show_filter: false });
    await setup(fetched);
    await openMenu();
    // nobody chose an order: priority, as the iPhone sorts
    expect(radio(t("sidebar.sort_priority"))).toBe(true);
    expect(radio(t("sidebar.sort_structural"))).toBe(false);
    expect(radio(t("sidebar.sort_updated"))).toBe(false);
    // the Filter is always there (#19163), a row of the ⋯ itself: no switch for it in the ⋯
    expect(menuRow("显示筛选")).toBeUndefined();
    expect(menuRow(t("lib-agent-filter.filter"))).toBeDefined();

    // a hub without `sort` keeps the order in its activity switch
    await act(async () => menuRow(t("sidebar.sort_updated"))!.click());
    await flush();
    expect(lastPut(fetched)).toEqual({ sort_by_activity: true });
    expect(radio(t("sidebar.sort_updated"))).toBe(true); // the menu stays open
    expect(puts(fetched).some(([, init]) => "show_filter" in JSON.parse(String((init as RequestInit).body)))).toBe(false);
  });

  it("saves the order on a hub that keeps one, so every device follows it (#18750)", async () => {
    const fetched = hub({ sort_by_activity: false, show_filter: false, sort: "", grouping: "" });
    await setup(fetched);
    await openMenu();
    await act(async () => menuRow(t("sidebar.sort_priority"))!.click());
    await flush();
    expect(lastPut(fetched)).toEqual({ sort: "priority" });
    expect(radio(t("sidebar.sort_priority"))).toBe(true);
  });

  it("keeps the order in this browser on a hub that does not have the fields", async () => {
    const fetched = vi.fn((url: string) => {
      const path = new URL(url, "http://x").pathname;
      if (path === "/api/v1/agents/display-settings") return json({ show_botmux: true, configured: true });
      return json(path === "/api/v1/sessions" ? { sessions } : { machines: [{ id: "mac", name: "工作电脑", online: true }] });
    });
    await setup(fetched);
    await openMenu();
    expect(radio(t("sidebar.sort_priority"))).toBe(true);
    await act(async () => menuRow(t("sidebar.sort_structural"))!.click());
    await flush();
    expect(puts(fetched)).toEqual([]);
    expect(localStorage.getItem("persona.agentSort")).toBe("structural");
    expect(menuRow("显示筛选")).toBeUndefined();
    expect(menuRow(t("lib-agent-filter.filter"))).toBeDefined();
  });
});
