// @vitest-environment jsdom
// Round 2 of the Persona section order (owner request, 2026-12-12): top to bottom the section must be
// 1. the main conversation row, 2. View all chats, 3. the recent chats list (directions, tags, waiting, Recent).
// Round 1 had put every other chat above the main row via the Section's pinnedAfter slot; this file pins the corrected order.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
const viewport = vi.hoisted(() => ({ narrow: false }));
vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({ get matches() { return query === "(max-width: 1023px)" && viewport.narrow; }, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false })) as typeof window.matchMedia;
});
import { initI18n, t } from "../i18n";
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
  viewport.narrow = false;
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

// The Persona section element (the group carrying the "Persona chats" heading).
const personaSection = (): HTMLElement =>
  [...host.querySelectorAll("button[aria-expanded]")]
    .find((b) => b.textContent?.includes("Persona chats"))!
    .closest("[data-sidebar-group]")!;

describe("Persona section order", () => {
  it("pins main chat -> View all chats -> the first recent chat row in explicit DOM order", async () => {
    await renderSidebar();

    // wide layout: exactly one main row, the section's first row (the head icon only renders narrow/without assistant)
    const mainRows = host.querySelectorAll<HTMLAnchorElement>("[data-main-chat-row]");
    expect(mainRows.length).toBe(1);
    const main = mainRows[0]!;
    // PersonaRow routes to the persona home route; identity is carried by the data attribute, not the href.
    // Upstream route restructure: "/" is the Start page; the main chat is "/persona" (mainChatHref).
    expect(main.getAttribute("href")).toBe("/persona");

    const section = personaSection();
    const viewAll = section.querySelector<HTMLAnchorElement>('a[href="/history"]')!;
    expect(viewAll).not.toBeNull();
    const firstChat = section.querySelector<HTMLAnchorElement>(`a[href="/persona/lead-1"]`)!;
    expect(firstChat).not.toBeNull();

    // the exact top-to-bottom anchor order inside the section, excluding the title's compose control
    const sectionLinks = [...section.querySelectorAll<HTMLAnchorElement>("a")]
      .filter((a) => a.getAttribute("href") !== "/persona/new");
    expect(sectionLinks[0]).toBe(main);
    expect(sectionLinks[1]).toBe(viewAll);
    expect(sectionLinks[2]).toBe(firstChat);

    // and the document-position contract for every other chat
    for (const id of ["lead-1", "recent-1", "old-1"]) {
      const other = host.querySelector<HTMLAnchorElement>(`a[href="/persona/${id}"]`)!;
      expect(other).not.toBeNull();
      expect(viewAll.compareDocumentPosition(other) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    }
  });

  it("keeps the main row first and View all above the list when the section is folded open again, and hides View all folded", async () => {
    localStorage.setItem("fold:persona", "1");
    await renderSidebar();

    const section = personaSection();
    // folded: the main row stays mounted and outside the inert fold body; View all is inside the folded body
    const main = section.querySelector<HTMLAnchorElement>("[data-main-chat-row]")!;
    expect(main.isConnected).toBe(true);
    expect(main.closest("[inert]")).toBeNull();
    expect(section.querySelector('a[href="/history"]')).toBeNull();

    const toggle = [...host.querySelectorAll<HTMLButtonElement>("button[aria-expanded]")]
      .find((b) => b.textContent?.includes("Persona chats"))!;
    await act(async () => toggle.click());
    await flush();

    const viewAll = section.querySelector<HTMLAnchorElement>('a[href="/history"]')!;
    const firstChat = section.querySelector<HTMLAnchorElement>(`a[href="/persona/lead-1"]`)!;
    expect(main.compareDocumentPosition(viewAll) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(viewAll.compareDocumentPosition(firstChat) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it("applies the same order in the narrow drawer: the header main row, then View all, then the chats", async () => {
    viewport.narrow = true;
    await renderSidebar();

    // the header keeps its icon-sized PersonaRow (no row variant in the section)
    const headerMain = host.querySelector<HTMLAnchorElement>(`a[aria-description="${t("sidebar.persona_main")}"]`);
    expect(headerMain).not.toBeNull();
    expect(host.querySelectorAll("[data-main-chat-row]")).toHaveLength(0);

    const section = personaSection();
    const viewAll = section.querySelector<HTMLAnchorElement>('a[href="/history"]')!;
    const firstChat = section.querySelector<HTMLAnchorElement>(`a[href="/persona/lead-1"]`)!;
    expect(viewAll.compareDocumentPosition(firstChat) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // the header main row precedes the whole section
    expect(headerMain!.compareDocumentPosition(section) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
});
