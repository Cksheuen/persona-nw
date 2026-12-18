// @vitest-environment jsdom
// task-sidebar.md (2026-12-11): the sidebar Agents title row keeps only the fold title, the pinned quick chip and +; the
// ⋯ list menu and the quick sort button left the sidebar (they stay on the full Agents page, views/agents/LocalAgentsTab,
// and on Highlights). The sidebar defaults to one chronological chat list fixed to newest updated-at first, with no
// FilterBar and no machine tabs. The grouped/paged implementations stay in source and are covered here with
// persona.agentChatList="0"; filter facets are driven through the shared filter store, the same state the removed menu
// wrote. The hover/focus hold of the retained grouped order (#11801) is kept verbatim.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
import { seedAgentsDisplay } from "../lib/agents-display";
import { DEFAULT_DIMENSION_FILTERS, filterAgentList, getAgentListFilters, resetAgentListFilters, setAgentListFilters } from "../lib/agent-list-filters";
import { connect, refresh, reset, upsertSession } from "../lib/store";
import type { Session } from "../lib/types";
import { Sidebar } from "./shell/navigation/Sidebar";
import { chatListParts } from "./agents/AgentFilterEntry";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
beforeAll(async () => { await chatListParts.load(); });
class FakeSocket {
  static all: FakeSocket[] = [];
  readyState = 0;
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  constructor() { FakeSocket.all.push(this); }
  send() {}
  close() { this.readyState = 3; }
  open() { this.readyState = 1; this.onopen?.(); }
  push(msg: Record<string, unknown>) { this.onmessage?.({ data: JSON.stringify(msg) }); }
}
const json = (body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } }));
const flush = async () => { for (let i = 0; i < 10; i++) await act(async () => { await Promise.resolve(); }); };
let host: HTMLDivElement, root: Root;
const sidebar = () => <Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />;
const agentsText = () => host.querySelector("[data-sidebar-agents]")?.textContent ?? "";
// the removed title-row ⋯; kept as an absence assertion in every case
const listMenu = () => host.querySelector<HTMLButtonElement>('[data-sidebar-agents] [data-testid="agents-list-menu"]');
const click = async (el: Element | null | undefined) => { await act(async () => { (el as HTMLElement).click(); }); await flush(); };
const display = (patch: { sort_by_activity?: boolean; show_filter?: boolean }) => seedAgentsDisplay({ show_botmux: true, configured: true, ...patch });

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  reset();
  resetAgentListFilters();
  FakeSocket.all = [];
  vi.stubGlobal("WebSocket", FakeSocket);
  history.replaceState(null, "", "/");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetAgentListFilters();
  vi.unstubAllGlobals();
});

describe("the retained grouped list's order", () => {
  beforeEach(() => { localStorage.setItem("persona.agentChatList", "0"); });
  const agent = (machine: string, id: string, title: string, at: string): Session => ({ machine_id: machine, session_id: id, title, cwd: `/code/${id}`, status: "idle", state: "idle", updated_at: at });
  const hub = async (sessions: Session[]) => {
    vi.stubGlobal("fetch", vi.fn((url: string) => {
      const path = new URL(url, "http://x").pathname;
      return json(path === "/api/v1/sessions" ? { sessions } : path === "/api/v1/machines" ? { machines: [{ id: "mac", name: "工作电脑", online: true }, { id: "box", name: "家里电脑", online: true }] } : {});
    }));
    await act(async () => { await refresh(); });
  };
  const before = [agent("mac", "a", "旧会话", "2026-01-01T01:00:00Z"), agent("box", "b", "新会话", "2026-01-01T02:00:00Z")];
  const touched = [agent("mac", "a", "旧会话", "2026-01-01T03:00:00Z"), before[1]!];
  const order = () => { const text = agentsText(); return text.indexOf("工作电脑") < text.indexOf("家里电脑") ? "mac first" : "box first"; };
  const hover = (on: boolean) => act(() => { host.querySelector("[data-sidebar-root]")!.dispatchEvent(new PointerEvent(on ? "pointerenter" : "pointerleave", { pointerType: "mouse" })); });

  it("is the hub's computer order until the sort is on, however recent the activity", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    localStorage.setItem("persona.agentSort", "updated"); // the old per-browser key means nothing now
    display({ sort_by_activity: false });
    await hub(before);
    act(() => root.render(sidebar()));
    await flush();
    expect(order()).toBe("mac first");
  });

  it("orders computers by their latest agent when on, and holds still while the pointer is over the sidebar", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    display({ sort_by_activity: true });
    await hub(before);
    act(() => root.render(sidebar()));
    await flush();
    expect(order()).toBe("box first");
    hover(true);
    act(() => upsertSession(touched[0]!)); // the first computer's agent is now the most recent
    await flush();
    expect(order()).toBe("box first");
    expect(agentsText()).toContain("旧会话"); // rows still update in place
    hover(false);
    await flush();
    expect(order()).toBe("mac first");
  });

  it("holds still while keyboard focus is in the sidebar, and moves once it leaves", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    display({ sort_by_activity: true });
    await hub(before);
    act(() => root.render(sidebar()));
    await flush();
    const button = host.querySelector<HTMLButtonElement>("[data-sidebar-agents] button")!;
    act(() => { button.focus(); });
    act(() => upsertSession(touched[0]!));
    await flush();
    expect(order()).toBe("box first");
    act(() => { button.blur(); });
    await flush();
    expect(order()).toBe("mac first");
  });
});

describe("the simplified sidebar's filter surface", () => {
  const sessions: Session[] = [
    { machine_id: "mac", session_id: "a", title: "旧会话", cwd: "/code/a", status: "idle", state: "idle", updated_at: "2026-01-01T01:00:00Z" },
    { machine_id: "mac", session_id: "b", title: "新会话", cwd: "/code/b", status: "idle", state: "idle", updated_at: "2026-01-02T01:00:00Z" },
  ];
  const setup = async () => {
    vi.stubGlobal("fetch", vi.fn((url: string) => {
      const path = new URL(url, "http://x").pathname;
      return json(path === "/api/v1/sessions" ? { sessions } : path === "/api/v1/machines" ? { machines: [{ id: "mac", name: "工作电脑", online: true }] } : {});
    }));
    await act(async () => { await refresh(); });
    act(() => root.render(sidebar()));
    await flush();
  };

  it("has no ⋯ or sort button; a ⌘K query still narrows the default chat list and shows its chip", async () => {
    display({ show_filter: false });
    filterAgentList("旧会话");
    await setup();
    // the removed chrome is gone from the sidebar title row
    expect(listMenu()).toBeNull();
    expect(host.querySelector("[data-sidebar-agents] [data-sidebar-sort-btn]")).toBeNull();
    expect(host.querySelector("[data-machine-tabs]")).toBeNull();
    // the query chip is drawn once its chunk is in
    await vi.waitFor(() => expect(host.querySelector('[data-chip="query"]')?.textContent).toContain("旧会话"));
    expect(getAgentListFilters().query).toBe("旧会话");
    // the default fixed-order chat list is narrowed to the one match
    const rows = () => [...host.querySelectorAll<HTMLElement>('[data-testid="agent-chatlist-row"]')];
    await vi.waitFor(() => expect(rows().length).toBe(1));
    expect(rows()[0]!.textContent).toContain("旧会话");
    // the hub's display flag never re-adds the menu
    display({ show_filter: true });
    await flush();
    expect(listMenu()).toBeNull();
    expect(getAgentListFilters().query).toBe("旧会话");
  });

  it("draws the list with no title menu on a hub that predates the display flag", async () => {
    seedAgentsDisplay({ show_botmux: true, configured: true });
    await setup();
    expect(listMenu()).toBeNull();
    expect(host.querySelector("[data-sidebar-agents] [data-sidebar-sort-btn]")).toBeNull();
    await vi.waitFor(() => expect(host.querySelector('[data-testid="agent-chatlist-section"]')).not.toBeNull());
    expect(agentsText()).toContain("旧会话");
  });
});

describe("the paged list's filters on the retained grouped path", () => {
  beforeEach(() => { localStorage.setItem("persona.agentChatList", "0"); });
  const row = (id: string, machine: string): Session => ({ machine_id: machine, session_id: id, title: id, cwd: "/code/demo", status: "idle", state: "idle", updated_at: id === "beta" ? "2026-01-02T00:00:00Z" : "2026-01-01T00:00:00Z" });
  let urls: string[];
  const setup = async (newestFirst = false, extraFeatures: string[] = []) => {
    urls = [];
    vi.stubGlobal("fetch", vi.fn((input: string) => {
      const url = new URL(input, "http://hub.example.com");
      if (url.pathname.endsWith("/sessions") && !url.pathname.includes("/agents/")) {
        urls.push(url.search);
        const only = url.searchParams.get("machine_id");
        const all = newestFirst ? [row("beta", "two"), row("alpha", "one")] : [row("alpha", "one"), row("beta", "two")];
        const rows = only ? all.filter((r) => r.machine_id === only) : all;
        if (url.searchParams.has("counts") && !url.searchParams.has("since")) return json({ total: rows.length, state: { working: rows.length }, machine: Object.fromEntries(rows.map((r) => [r.machine_id, 1])), group: {}, project: {}, revision: "r1" });
        return json({ sessions: rows, remove: [], added: [], has_more: false, revision: "r1", total: rows.length });
      }
      if (url.pathname.endsWith("/machines")) return json({ machines: [{ id: "one", name: "第一台", online: true }, { id: "two", name: "第二台", online: true }] });
      if (url.pathname.endsWith("/pins")) return json({ sessions: [], spaces: [] });
      if (url.pathname.endsWith("/todos")) return json({ todos: [] });
      return json({});
    }));
    act(() => {
      connect();
      const socket = FakeSocket.all.at(-1)!;
      socket.open();
      socket.push({ type: "hello", features: ["sessions_list", "sessions_lookup", "sessions_todo", "sessions_agents_only", ...extraFeatures] });
    });
    await flush();
    act(() => root.render(sidebar()));
    await flush();
  };
  const setMachineFacet = async (machine: string) => {
    await act(async () => { setAgentListFilters({ ...DEFAULT_DIMENSION_FILTERS, machines: [machine] }); await Promise.resolve(); });
    await flush();
  };

  it("has no title menu, narrows the paged read by the computer from the filter store, and shows its chip", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    display({ show_filter: true });
    await setup();
    expect(host.querySelector("[data-paged-sessions]")).not.toBeNull();
    expect(listMenu()).toBeNull();
    await setMachineFacet("two");
    await vi.waitFor(() => expect(urls.some((u) => u.includes("machine_id=two"))).toBe(true));
    await vi.waitFor(() => expect(host.querySelector('[data-chip="machines:two"]')?.textContent).toContain("第二台"));
    expect(host.querySelector("[data-paged-sessions]")).not.toBeNull(); // still the paged list
    await click(host.querySelector('[data-testid="scoped-filter-reset"]'));
    await vi.waitFor(() => expect(host.querySelector('[data-chip="machines:two"]')).toBeNull());
    expect(getAgentListFilters().machines).toEqual([]);
  });

  it("falls back to the complete list with agent_view for a choice the hub cannot express, and back when cleared", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    display({ show_filter: false });
    await setup(false, ["agent_view"]);
    expect(host.querySelector("[data-paged-sessions]")).not.toBeNull();
    await act(async () => { setAgentListFilters({ ...DEFAULT_DIMENSION_FILTERS, pinnedOnly: true }); await Promise.resolve(); });
    await flush();
    expect(host.querySelector("[data-paged-sessions]")).toBeNull();
    await vi.waitFor(() => expect(host.querySelector('[data-chip="pinned"]')).not.toBeNull());
    await click(host.querySelector('[data-testid="scoped-filter-reset"]'));
    await vi.waitFor(() => expect(host.querySelector("[data-paged-sessions]")).not.toBeNull());
  });

  it("keeps the paged list with agent_view while the legacy display flag is off, without a sidebar menu", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    display({ show_filter: false });
    await setup(false, ["agent_view"]);
    expect(host.querySelector("[data-paged-sessions]")).not.toBeNull();
    expect(listMenu()).toBeNull();
  });

  const names = () => { const text = agentsText(); return text.indexOf("第一台") < text.indexOf("第二台") ? "first computer first" : "second computer first"; };
  // both names drawn before their order means anything: with neither drawn, names() would report "second computer first"
  const drawn = () => vi.waitFor(async () => {
    await flush();
    expect(agentsText()).toContain("第一台");
    expect(agentsText()).toContain("第二台");
  });

  it("keeps the hub's computer order on the paged list, though the newest session is on the second computer", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    await setup(true);
    display({ sort_by_activity: false });
    await flush();
    expect(host.querySelector("[data-paged-sessions]")).not.toBeNull();
    await drawn();
    expect(names()).toBe("first computer first");
  });

  it("orders the paged list's computers by their newest session when the sort is on", async () => {
    localStorage.setItem("persona.agentGrouping", "machine");
    await setup(true);
    display({ sort_by_activity: true });
    await flush();
    await drawn();
    expect(names()).toBe("second computer first");
  });
});
