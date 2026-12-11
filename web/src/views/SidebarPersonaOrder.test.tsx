// @vitest-environment jsdom
// Task 2.1 (task-sidebar.md): the Persona section lists every other Persona conversation ABOVE the main conversation.
// The main chat row is the section's last row, never the pinned first row it used to be.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ matches: false, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
import { initI18n } from "../i18n";
import { resetDirectionNames } from "../lib/direction-names";
import { resetDirectionTree } from "../lib/direction-tree";
import { resetSidebarPrefs } from "../lib/sidebar-pages";
import { refresh, reset } from "../lib/store";
import type { Machine, Session } from "../lib/types";
import { Sidebar } from "./Sidebar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const machines: Machine[] = [{ id: "hub", name: "Home Hub", online: true }];
const chat = (id: string, title: string, at: string, extra: Partial<Session> = {}): Session => ({
  machine_id: "hub", session_id: id, title, cwd: "/persona", status: "idle", state: "idle", assistant: true, updated_at: at, ...extra,
});
const mainChat = chat("main-1", "Persona", "2026-12-09T10:00:00Z");
const leadChat = chat("lead-1", "Launch prep", "2026-12-09T11:00:00Z", { origin: "spawned" });
const recentChat = chat("recent-1", "Weekly notes", "2026-12-09T12:00:00Z", { origin: "spawned" });
// an older ordinary chat so the Recent group has more than one row
const olderChat = chat("old-1", "Old notes", "2026-12-01T10:00:00Z", { origin: "spawned" });

const answers: Record<string, unknown> = {
  "/api/v1/assistant": { machine_id: "hub", online: true, main: "main-1", leaders: ["lead-1"], conversations: [mainChat, leadChat, recentChat, olderChat] },
  "/api/v1/assistant/directions/tree": {
    directions: [{ id: "lead-1", name: "Launch prep", running: false, counts: { doing: 0, needs_you: 0, user_check: 0 }, tasks: [] }],
  },
  "/api/v1/machines": { machines },
  "/api/v1/sessions": { sessions: [mainChat, leadChat, recentChat, olderChat] },
  "/api/v1/extensions/ui": { places: [] },
  "/api/v1/todos": { todos: [] },
};

let host: HTMLDivElement;
let root: Root;
const flush = async () => {
  for (let i = 0; i < 10; i++) await act(async () => { await Promise.resolve(); });
  await act(async () => { await vi.dynamicImportSettled(); });
};

beforeEach(async () => {
  localStorage.clear();
  sessionStorage.clear();
  reset();
  resetSidebarPrefs();
  resetDirectionTree();
  resetDirectionNames();
  await initI18n("en");
  vi.stubGlobal("fetch", vi.fn((input: string) => {
    const url = new URL(input, "http://hub.example.com");
    return Promise.resolve(new Response(JSON.stringify(answers[url.pathname] ?? {}), { headers: { "Content-Type": "application/json" } }));
  }));
  history.replaceState(null, "", "/");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetSidebarPrefs();
  resetDirectionTree();
  resetDirectionNames();
  vi.unstubAllGlobals();
});

describe("Persona section order", () => {
  it("renders every other Persona chat before the main conversation row", async () => {
    await act(() => refresh());
    act(() => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
    await flush();

    // wide layout: exactly one main row, the section's last row (the head icon only renders narrow/without assistant)
    const mainRows = host.querySelectorAll<HTMLAnchorElement>("[data-main-chat-row]");
    expect(mainRows.length).toBe(1);
    const main = mainRows[0]!;
    // PersonaRow routes to the persona home route; identity is carried by the data attribute, not the href
    expect(main.getAttribute("href")).toBe("/");

    for (const id of ["lead-1", "recent-1", "old-1"]) {
      const other = host.querySelector<HTMLAnchorElement>(`a[href="/persona/${id}"]`)!;
      expect(other).not.toBeNull();
      // the other chat precedes the main row in document order
      expect(other.compareDocumentPosition(main) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0);
    }

    // the last real conversation link in the scroll column precedes the main row too
    const personaLinks = [...host.querySelectorAll<HTMLAnchorElement>("[data-sidebar-rows] a[href^='/persona/']")]
      .filter((a) => !a.getAttribute("href")?.endsWith("/new"));
    const lastOther = personaLinks.at(-1)!;
    expect(lastOther.compareDocumentPosition(main) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0);
  });
});
