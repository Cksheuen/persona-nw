// @vitest-environment jsdom
// The simplified sidebar no longer draws By-machine computer tabs (the owner, 2026-12-11): it is one chronological
// list. This file keeps the absence contract for the old tab strip and covers the Pinned group's drag order, which still
// goes to the hub's pin list (PUT /pins) that every device lists them by.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { seedAgentsDisplay } from "../lib/agents-display";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
import { connect, refresh, reset } from "../lib/store";
import type { Machine, Session } from "../lib/types";
import { Sidebar } from "./shell/navigation/Sidebar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

class FakeSocket {
  static OPEN = 1;
  readyState = 0;
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  onclose: ((ev: { code: number }) => void) | null = null;
  send() {}
  close() { this.readyState = 3; }
}

const machines: Machine[] = [{ id: "mac", name: "工作电脑", online: true }, { id: "studio", name: "工作室", online: true }];
const row = (machine_id: string, session_id: string, title: string, space: string): Session => ({
  machine_id, session_id, title, cwd: `/code/${space}`, status: "working", state: "working", space_id: `sp-${space}`, space_name: space, slot_id: `t-${session_id}`,
});
const sessions = [
  row("mac", "s1", "改发布脚本", "weather"),
  row("mac", "s2", "补单元测试", "weather"),
  row("studio", "s3", "迁移博客", "blog"),
  row("studio", "s4", "整理照片", "photos"),
];

const json = (body: unknown) => Promise.resolve(new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } }));
let pins = { spaces: [] as string[], sessions: [] as string[] };
const puts: unknown[] = [];
const hub = vi.fn((url: string, init?: RequestInit) => {
  const path = new URL(url, "http://hub").pathname;
  if (path.endsWith("/api/v1/pins")) {
    if (init?.method === "PUT") {
      const body = JSON.parse(String(init.body));
      puts.push(body);
      pins = body;
    }
    return json(pins);
  }
  if (path.endsWith("/api/v1/sessions")) return json({ sessions });
  if (path.endsWith("/api/v1/machines")) return json({ machines });
  return json({});
});

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const render = async () => {
  await refresh();
  connect();
  act(() => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
  await flush();
};
const block = () => host.querySelector<HTMLElement>("[data-sidebar-agents]")!;

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  reset();
  seedAgentsDisplay({ show_botmux: true, configured: true });
  localStorage.setItem("persona.agentGrouping", "machine");
  // this file pins the retained grouped/pinned paths; the sidebar's default is the lazy chat list
  localStorage.setItem("persona.agentChatList", "0");
  pins = { spaces: [], sessions: [] };
  puts.length = 0;
  vi.stubGlobal("WebSocket", FakeSocket);
  vi.stubGlobal("fetch", hub);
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

describe("the machine tabs are gone from the simplified sidebar", () => {
  it("never draws the tab strip and ignores the stored tab, even under By machine", async () => {
    localStorage.setItem("persona.agentMachineTab", "studio");
    await render();
    expect(block().querySelector("[data-machine-tabs]")).toBeNull();
    // the stored tab no longer narrows the list: every computer's Agent stays in the one chronological list
    expect(block().textContent).toContain("迁移博客");
    expect(block().textContent).toContain("改发布脚本");
  });
});

describe("dragging a pinned Agent", () => {
  /** A drag event as a browser fires it: a pointer's height and the transfer the page writes the row's key into. */
  const drag = (type: string, el: Element, clientY = 0) => {
    const ev = new MouseEvent(type, { bubbles: true, cancelable: true, clientY });
    Object.defineProperty(ev, "dataTransfer", { value: { setData() {}, effectAllowed: "", dropEffect: "" } });
    el.dispatchEvent(ev);
  };
  const pinRows = () => [...block().querySelectorAll<HTMLElement>("[data-pin-row]")];

  it("puts it where it is dropped and tells the hub the new order", async () => {
    pins = { spaces: [], sessions: ["mac/s1", "studio/s3", "studio/s4"] };
    await render();
    expect(pinRows().map((r) => r.dataset.pinRow)).toEqual(["mac/s1", "studio/s3", "studio/s4"]);
    const [first, , last] = pinRows();
    act(() => drag("dragstart", first));
    // over the lower half of the last row (jsdom's rows have no height: any height below their top is the lower half)
    act(() => drag("dragover", last, 10));
    expect(last.querySelector("[data-pin-line]")).not.toBeNull();
    await act(async () => drag("drop", last, 10));
    await act(async () => { await vi.dynamicImportSettled(); });
    await flush();
    expect(puts).toEqual([{ spaces: [], sessions: ["studio/s3", "studio/s4", "mac/s1"] }]);
    expect(pinRows().map((r) => r.dataset.pinRow)).toEqual(["studio/s3", "studio/s4", "mac/s1"]);
    expect(block().querySelector("[data-pin-line]")).toBeNull();
  });

  it("changes nothing for a drop on the row it started from", async () => {
    pins = { spaces: [], sessions: ["mac/s1", "studio/s3"] };
    await render();
    const [first] = pinRows();
    act(() => drag("dragstart", first));
    act(() => drag("dragover", first, 10));
    await act(async () => drag("drop", first, 10));
    act(() => drag("dragend", first));
    await flush();
    expect(puts).toEqual([]);
  });
});
