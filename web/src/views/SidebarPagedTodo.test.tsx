// @vitest-environment jsdom
// The sidebar's paged Agents list by to-do (#6662): the complete list's grouping bar, a section per open to-do read by
// `todo=<id>`, open, then "Not on a to-do" folded; no complete list is read. A hub without `sessions_todo` gets the
// complete list for By to-do, and the same bar.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
import { loadPages } from "../lib/lazy-page";
import { chooseAgentSort, saveAgentsDisplay, refreshAgentsDisplay } from "../lib/agents-display";
import { AGENT_GROUPINGS, agentGrouping } from "../lib/agent-groups";
import { setAgentsFolded } from "../lib/sidebar-api";
import { connect, reset } from "../lib/store";
import type { Todo } from "../lib/todos";
import type { Session } from "../lib/types";
import { Sidebar } from "./shell/navigation/Sidebar";
import { LocalAgentsTab } from "./agents/LocalAgentsTab";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
class FakeSocket {
  static OPEN = 1;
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
const at = (minute: number) => `2026-01-01T00:${String(minute).padStart(2, "0")}:00Z`;
const row = (id: string, minute: number, todo?: { id: string; title: string }, state: Session["state"] = "idle", extra: Partial<Session> = {}): Session =>
  ({ machine_id: "mac", session_id: id, title: id, cwd: "/code/app", status: state === "working" ? "working" : "idle", state, updated_at: at(minute), pane_id: `w${minute}:p1`, ...(todo ? { todo } : {}), ...extra }) as Session;
const SHIP = { id: "todo_ship", title: "Ship 1.3" }, REVIEW = { id: "todo_review", title: "Submit for review" };
const ROWS = [row("Widget tests", 9, SHIP, "working"), row("Release notes", 8, REVIEW), row("Screenshots", 7, REVIEW), row("Sort downloads", 6),
  row("Waiting on CI", 5, undefined, "working", { background_waiting: true }), row("Weekly numbers", 4, undefined, "needs_you", { pane_id: "botmux:x" })];
let rowsNow = ROWS;
let showBotmux = true;
const origin = (r: Session) => (r.pane_id?.startsWith("botmux:") ? "feishu" : "terminal");
const TODOS: Todo[] = [
  { id: SHIP.id, title: SHIP.title, created_at: at(1), updated_at: at(9), agents: [] },
  { id: REVIEW.id, title: REVIEW.title, created_at: at(2), updated_at: at(8), agents: [] },
];
const json = (body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } }));
let host: HTMLDivElement, root: Root;
const flush = async () => { for (let i = 0; i < 12; i++) await act(async () => { await Promise.resolve(); }); };

async function render(features: string[]) {
  const fetch = vi.fn((input: string, init?: RequestInit) => {
    const url = new URL(input, "http://hub.example.com");
    const q = url.searchParams;
    if (url.pathname.endsWith("/agents/display-settings")) {
      if (init?.method === "PUT") showBotmux = JSON.parse(String(init.body)).show_botmux;
      return json({show_botmux: showBotmux, configured: true});
    }
    if (url.pathname.endsWith("/sessions")) {
      const todo = q.get("todo"), state = q.get("state"), machine = q.get("machine_id"), waiting = q.get("waiting"), only = q.get("pane_source"), not = q.get("exclude_pane_source");
      const rows = rowsNow.filter((r) => (!todo || (todo === "none" ? !r.todo : r.todo?.id === todo)) && (!state || r.state === state) && (!machine || r.machine_id === machine) &&
        (!waiting || Boolean(r.background_waiting) === (waiting === "1")) && (!only || origin(r) === only) && (!not || origin(r) !== not));
      if (q.has("counts")) {
        const count = (key: (r: Session) => string) => rows.reduce<Record<string, number>>((m, r) => ({ ...m, [key(r)]: (m[key(r)] ?? 0) + 1 }), {});
        return json({ total: rows.length, state: count((r) => r.state!), machine: count((r) => r.machine_id), group: {}, project: {}, todo: count((r) => r.todo?.id ?? ""),
          pane_source: count(origin), background_waiting: rows.filter((r) => r.background_waiting).length, revision: "r1" });
      }
      return json({ sessions: rows, remove: [], has_more: false, revision: "r1", total: rows.length });
    }
    if (url.pathname.endsWith("/pins")) return json({ sessions: [], spaces: [] });
    if (url.pathname.endsWith("/machines")) return json({ machines: [{ id: "mac", name: "MacBook", online: true }, { id: "linux", name: "Linux box", online: true }] });
    if (url.pathname.endsWith("/todos")) return json({ todos: TODOS });
    return json({});
  });
  vi.stubGlobal("fetch", fetch);
  act(() => {
    connect();
    const socket = FakeSocket.all.at(-1)!;
    socket.open();
    socket.push({ type: "hello", features });
  });
  await flush();
  act(() => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
  await flush();
  return fetch;
}
// The grouping radios used to live in the Agents title row's ⋯; the simplified sidebar removed that menu. The grouping
// stays the stored pref, and its retained catalog keeps the same five choices in the same order, By to-do first.
const groupingKeys = () => AGENT_GROUPINGS.map((g) => g.key);
const currentGrouping = () => agentGrouping(localStorage.getItem("persona.agentGrouping"));
const agentsBlock = () => host.querySelector<HTMLElement>("[data-sidebar-agents]")!;
const sections = () => [...host.querySelectorAll<HTMLElement>("[data-session-group]")];
const heading = (section: HTMLElement) => section.querySelector<HTMLButtonElement>("button[aria-expanded]")!;
const rowTexts = (section: HTMLElement) => [...section.querySelectorAll<HTMLElement>("[data-session-row] a")].map((a) => a.querySelector("span.truncate")?.textContent ?? "");
const paths = (fetch: ReturnType<typeof vi.fn>) => fetch.mock.calls.map(([input]) => new URL(input as string, "http://hub.example.com")).filter((u) => u.pathname.endsWith("/api/v1/sessions"));

beforeEach(() => {
  rowsNow = ROWS;
  showBotmux = true;
  localStorage.clear();
  // The paged/grouped Agents machinery is the retained opt-out path: the product defaults to one chronological chat list.
  localStorage.setItem("persona.agentChatList", "0");
  reset();
  FakeSocket.all = [];
  vi.stubGlobal("WebSocket", FakeSocket);
  history.replaceState(null, "", "/");
  host = document.createElement("div"); document.body.append(host); root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount()); host.remove(); reset(); vi.useRealTimers(); vi.unstubAllGlobals();
  // the order this browser keeps lives past a test: back to the default
  chooseAgentSort("priority");
});

beforeAll(() => loadPages(), 60_000);

describe("the sidebar's paged Agents by to-do", () => {
  it("draws each open to-do as an open section of its Agents, then Not on a to-do folded, under the complete list's bar", async () => {
    const fetch = await render(["sessions_list", "sessions_lookup", "sessions_agents_only", "sessions_todo"]);
    expect(host.querySelector("[data-paged-sessions]")).not.toBeNull();
    // the retained grouping catalog still offers the five groupings in order, By to-do first and the default checked
    expect(groupingKeys()).toEqual(["todo", "machine", "repo", "space", "state"]);
    expect(currentGrouping()).toBe("todo");
    // the title-row ⋯ and sort button that carried those radios left the sidebar
    expect(agentsBlock().querySelector('[data-testid="agents-list-menu"]')).toBeNull();
    expect(agentsBlock().querySelector("[data-sidebar-sort-btn]")).toBeNull();
    expect(document.querySelector('[role="menu"]')).toBeNull();
    // the To-dos page's order (sortTodos), its titles
    expect(sections().map((s) => [heading(s).textContent, heading(s).getAttribute("aria-expanded")])).toEqual([
      ["Submit for review", "true"], ["Ship 1.3", "true"], ["未关联待办", "false"],
    ]);
    const [review, ship, none] = sections();
    expect(rowTexts(ship)).toEqual([expect.stringMatching(/^Widget tests/)]);
    expect(rowTexts(review)).toEqual([expect.stringMatching(/^Release notes/), expect.stringMatching(/^Screenshots/)]);
    // folded, it reads nothing
    expect(rowTexts(none)).toEqual([]);
    const reads = paths(fetch);
    expect(reads.map((u) => u.searchParams.get("todo")).filter(Boolean).sort()).toEqual(["todo_review", "todo_ship"]);
    expect(reads.some((u) => u.searchParams.get("summary") === "0" || !u.search)).toBe(false);
  });

  it("reads the complete list for By to-do on a hub that cannot list sessions by to-do, with the same bar", async () => {
    const fetch = await render(["sessions_list", "sessions_lookup", "sessions_agents_only"]);
    expect(host.querySelector("[data-paged-sessions]")).toBeNull();
    // By to-do stays the default grouping even when the hub cannot page by to-do; the ⋯ is gone from the header
    expect(groupingKeys()).toEqual(["todo", "machine", "repo", "space", "state"]);
    expect(currentGrouping()).toBe("todo");
    expect(agentsBlock().querySelector('[data-testid="agents-list-menu"]')).toBeNull();
    expect(paths(fetch).some((u) => u.searchParams.get("summary") === "0" || !u.search)).toBe(true);
    expect(host.textContent).toContain("Ship 1.3");
  });

  it("shows the complete list's quick filters where the hub selects them, and reads each chip as the complete list matches it", async () => {
    localStorage.setItem("persona.agentFilter", "working");
    const fetch = await render(["sessions_list", "sessions_lookup", "sessions_agents_only", "sessions_todo", "sessions_quick_filters"]);
    const chips = () => [...host.querySelectorAll<HTMLButtonElement>('[role="radiogroup"][aria-label="快速筛选"] button')];
    expect(chips().map((b) => b.getAttribute("aria-label"))).toEqual(["全部", "需要你 1", "进行中 1", "后台等待中 1", "飞书群 1"]); // In a tab is no longer offered
    const filterBar = host.querySelector('[role="radiogroup"][aria-label="快速筛选"]')!.parentElement!;
    expect([...filterBar.querySelectorAll("button")]).toEqual(chips());
    // the choice the complete list keeps: Working, without the one waiting in the background
    expect(chips().find((b) => b.getAttribute("aria-checked") === "true")!.textContent).toMatch(/^进行中/);
    const reads = () => paths(fetch).map((u) => u.searchParams);
    expect(reads().some((q) => q.get("state") === "working" && q.get("waiting") === "0")).toBe(true);
    await act(async () => chips().find((b) => b.textContent!.startsWith("飞书群"))!.click());
    await flush();
    expect(localStorage.getItem("persona.agentFilter")).toBe("feishu");
    expect(reads().some((q) => q.get("pane_source") === "feishu" && !q.has("state"))).toBe(true);
    // The Settings write hides its origin from every read; a stale selection
    // resolves to All without changing either saved preference.
    fetch.mockClear();
    await act(async () => saveAgentsDisplay(false));
    await flush();
    expect(localStorage.getItem("persona.agentFilter")).toBe("feishu");
    expect(reads().length).toBeGreaterThan(0);
    expect(reads().every((q) => q.get("exclude_pane_source") === "feishu")).toBe(true);
    expect(chips().some((b) => b.textContent!.startsWith("飞书群"))).toBe(false);
    expect([...filterBar.querySelectorAll("button")]).toEqual(chips());
    expect(chips().find((b) => b.getAttribute("aria-checked") === "true")!.textContent).toBe("全部");
    // Another browser switched it back; the next refresh restores the rows/filter.
    showBotmux = true;
    await act(async () => refreshAgentsDisplay()); await flush();
    expect(chips().map((b) => b.getAttribute("aria-label"))).toContain("飞书群 1");
    expect([...filterBar.querySelectorAll("button")]).toEqual(chips());
  });

  it("uses the same setting for complete lists without changing inventory or the old filter", async () => {
    localStorage.setItem("persona.agentFilter", "feishu");
    const fetch = await render(["sessions_list", "sessions_lookup", "sessions_agents_only"]);
    expect(host.textContent).toContain("Weekly numbers");
    fetch.mockClear();
    await act(async () => saveAgentsDisplay(false)); await flush();
    expect(host.textContent).not.toContain("Weekly numbers");
    expect(host.textContent).toContain("Waiting on CI");
    expect(localStorage.getItem("persona.agentFilter")).toBe("feishu");
    expect(host.querySelector('[role="radio"][aria-label^="飞书群"]')).toBeNull();
    expect(fetch.mock.calls.filter(([input]) => String(input).includes("/machines/")).length).toBe(0);
    showBotmux = true;
    await act(async () => refreshAgentsDisplay()); await flush();
    expect(host.textContent).toContain("Weekly numbers");
  });

  it("keeps the paged list's own state chips on a hub that cannot select the quick filters", async () => {
    await render(["sessions_list", "sessions_lookup", "sessions_agents_only", "sessions_todo"]);
    const chips = [...host.querySelectorAll('[role="radiogroup"][aria-label="快速筛选"] button')].map((b) => b.textContent);
    expect(chips).toContain("全部");
    expect(chips.some((c) => c!.startsWith("已看"))).toBe(true);
  });

  it("folds all paged sections through the retained fold-all action; the title ⋯ and its rows left the sidebar, the archive entry stays on the full page", async () => {
    await render(["sessions_list", "sessions_lookup", "sessions_agents_only", "sessions_todo", "agent_session_archives"]);
    // the simplified sidebar header keeps no ⋯, sort button or menu radios
    expect(agentsBlock().querySelector('[data-testid="agents-list-menu"]')).toBeNull();
    expect(agentsBlock().querySelector("[data-sidebar-sort-btn]")).toBeNull();
    expect(document.querySelectorAll('[role="menuitemradio"]')).toHaveLength(0);
    // there is no standalone archive icon of its own in the sidebar
    expect(host.querySelector('[aria-label="已归档会话"]')).toBeNull();
    // fold all / expand all is the same sidebar-api action the removed ⋯ rows invoked
    const open = () => sections().map((s) => heading(s).getAttribute("aria-expanded"));
    expect(open()).toEqual(["true", "true", "false"]);
    await act(async () => { setAgentsFolded(true); await Promise.resolve(); });
    await flush();
    expect(open()).toEqual(["false", "false", "false"]);
    await act(async () => { setAgentsFolded(false); await Promise.resolve(); });
    await flush();
    expect(open()).toEqual(["true", "true", "true"]);
    // the full Agents page retains the menu: its last entry is the archived Agents, exactly once
    act(() => root.render(
      <LocalAgentsTab
        reg={() => () => {}}
        hover={() => {}}
        activeKey=""
        go={() => () => {}}
        onNewAgent={() => {}}
        localOnly={{ includeDispatched: true, onToggleIncludeDispatched: () => {}, dispatchedKeys: new Set() }}
        hubUnreachable={false}
      />,
    ));
    await flush();
    await act(async () => vi.dynamicImportSettled());
    await flush();
    const pageMenu = host.querySelector<HTMLButtonElement>('[data-testid="agents-list-menu"]')!;
    expect(pageMenu).not.toBeNull();
    await act(async () => pageMenu.click());
    await flush();
    expect(menuItems().filter((label) => label === "已归档会话")).toHaveLength(1);
    expect(menuItems().at(-1)).toBe("已归档会话");
  });

  it("keeps machine groups and tab rows stable through activity, hover, focus, refresh and reload (#11801)", async () => {
    rowsNow = [
      row("z-first", 1, undefined, "idle", { space_id: "alpha", space_name: "Alpha", space_index: 0, slot_id: "z-first", slot_index: 0 }),
      row("a-second", 9, undefined, "idle", { space_id: "alpha", space_name: "Alpha", space_index: 0, slot_id: "a-second", slot_index: 1 }),
      row("linux-one", 8, undefined, "idle", { machine_id: "linux", space_id: "gamma", space_name: "Gamma", space_index: 0, slot_id: "linux-one", slot_index: 0 }),
    ];
    const features = ["sessions_list", "sessions_lookup", "sessions_agents_only", "sessions_todo", "agent_session_archives"];
    // The grouping and the Fixed order used to be chosen from the title-row ⋯; drive the same stored preconditions.
    localStorage.setItem("persona.agentGrouping", "machine");
    await act(async () => { chooseAgentSort("structural"); await Promise.resolve(); });
    await render(features);
    expect(currentGrouping()).toBe("machine");
    expect(localStorage.getItem("persona.agentSort")).toBe("structural");
    // the stable order of computers, workspaces and tabs (#11801) is Fixed order; Priority (the default) moves a
    // row by its state as the iPhone does
    const keys = () => sections().map((s) => s.getAttribute("data-session-group"));
    const macRows = () => rowTexts(sections().find((s) => s.getAttribute("data-session-group") === "mac")!);
    expect(keys()).toEqual(["mac", "linux"]);
    expect(macRows()).toEqual([expect.stringMatching(/^z-first/), expect.stringMatching(/^a-second/)]);

    const focused = sections().find((s) => s.getAttribute("data-session-group") === "mac")!.querySelector<HTMLAnchorElement>('a[href="/s/mac/z-first"]')!;
    act(() => {
      focused.dispatchEvent(new MouseEvent("mouseover", { bubbles: true }));
      focused.focus();
    });
    rowsNow = [
      ...rowsNow.map((r) => r.session_id === "z-first" ? { ...r, state: "needs_you" as const, updated_at: at(20) } : r),
      row("linux-two", 21, undefined, "idle", { machine_id: "linux" }), row("linux-three", 22, undefined, "idle", { machine_id: "linux" }),
    ];
    vi.useFakeTimers();
    await act(async () => {
      FakeSocket.all.at(-1)!.push({ type: "sessions_list" });
      await vi.advanceTimersByTimeAsync(2_100);
    });
    await flush();
    expect(keys()).toEqual(["mac", "linux"]);
    expect(macRows()).toEqual([expect.stringMatching(/^z-first/), expect.stringMatching(/^a-second/)]);
    expect(document.activeElement).toBe(focused);

    act(() => root.unmount());
    reset();
    root = createRoot(host);
    await render(features);
    expect(keys()).toEqual(["mac", "linux"]);
    expect(macRows()).toEqual([expect.stringMatching(/^z-first/), expect.stringMatching(/^a-second/)]);
  });
});
const menuItems = () => [...document.querySelectorAll('[role^="menuitem"]')].map((el) => el.textContent);
