// @vitest-environment jsdom
// ui-fix1 item 2: folding the "Persona chats" section must not hide the main conversation. The main chat row lives in
// the section's pinned slot above the foldable Collapse, so it stays mounted, non-inert and reachable while the other
// chats fold away; expanded (round 2, owner 2026-12-12) it is the section's first row, above View all and the chats.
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
import { Sidebar } from "./shell/navigation/Sidebar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const machines: Machine[] = [{ id: "hub", name: "Home Hub", online: true }];
const chat = (id: string, title: string, at: string, extra: Partial<Session> = {}): Session => ({
  machine_id: "hub", session_id: id, title, cwd: "/persona", status: "idle", state: "idle", assistant: true, updated_at: at, ...extra,
});
const mainChat = chat("main-1", "Persona", "2026-12-09T10:00:00Z");
const leadChat = chat("lead-1", "Launch prep", "2026-12-09T11:00:00Z", { origin: "spawned" });
const recentChat = chat("recent-1", "Weekly notes", "2026-12-09T12:00:00Z", { origin: "spawned" });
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

const renderSidebar = async () => {
  await act(() => refresh());
  act(() => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
  await flush();
};

const personaToggle = (): HTMLButtonElement =>
  [...host.querySelectorAll<HTMLButtonElement>("button[aria-expanded]")]
    .find((b) => b.textContent?.includes("Persona chats"))!;
const personaGroup = (): HTMLElement => personaToggle().closest("[data-sidebar-group]")!;
const mainRow = (): HTMLAnchorElement => personaGroup().querySelector<HTMLAnchorElement>("[data-main-chat-row]")!;

describe("Persona chats fold keeps the main conversation visible (ui-fix1)", () => {
  it("keeps the main row mounted outside the inert fold when the section starts folded", async () => {
    localStorage.setItem("fold:persona", "1");
    await renderSidebar();

    expect(personaToggle().getAttribute("aria-expanded")).toBe("false");
    const main = mainRow();
    expect(main).not.toBeNull();
    expect(main.isConnected).toBe(true);
    // Upstream route restructure: "/" is now the Start page and the main chat lives at "/persona" (mainChatHref).
    expect(main.getAttribute("href")).toBe("/persona");
    // the row must not live inside the folded (inert) collapse body
    expect(main.closest("[inert]")).toBeNull();
    // the other chats are folded away (lazy collapse unmounted them)
    expect(host.querySelector('a[href="/persona/lead-1"]')).toBeNull();
    expect(host.querySelector('a[href="/persona/recent-1"]')).toBeNull();
  });

  it("keeps the main row before the other chats expanded and outside the fold after clicking it shut", async () => {
    await renderSidebar();

    // expanded: the main row precedes every other chat
    expect(personaToggle().getAttribute("aria-expanded")).toBe("true");
    const main = mainRow();
    for (const id of ["lead-1", "recent-1", "old-1"]) {
      const other = host.querySelector<HTMLAnchorElement>(`a[href="/persona/${id}"]`)!;
      expect(main.compareDocumentPosition(other) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    }

    // folding via the heading
    await act(async () => personaToggle().click());
    await flush();
    expect(personaToggle().getAttribute("aria-expanded")).toBe("false");

    const foldedMain = mainRow();
    expect(foldedMain.isConnected).toBe(true);
    expect(foldedMain.closest("[inert]")).toBeNull();
    // the fold body (the inert wrapper passed into Collapse) contains the other chats, not the main row
    const inertBody = personaGroup().querySelector<HTMLElement>("[inert]");
    expect(inertBody).not.toBeNull();
    expect(inertBody!.contains(foldedMain)).toBe(false);
    // and the main row is drawn before the fold body in document order (the pinned slot)
    expect(foldedMain.compareDocumentPosition(inertBody!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    // reopen: the other chats return after the main row
    await act(async () => personaToggle().click());
    await flush();
    expect(personaToggle().getAttribute("aria-expanded")).toBe("true");
    expect(host.querySelector('a[href="/persona/lead-1"]')).not.toBeNull();
    expect(mainRow().compareDocumentPosition(host.querySelector('a[href="/persona/lead-1"]')!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});
