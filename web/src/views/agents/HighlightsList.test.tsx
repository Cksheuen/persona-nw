// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
  globalThis.IntersectionObserver ??= class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof IntersectionObserver;
  window.matchMedia ??= ((query: string) => ({
    matches: false, media: query, onchange: null,
    addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false,
  })) as typeof window.matchMedia;
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
});

import { t } from "../../i18n";
import { setToken } from "../../lib/api";
import { resetHighlightsCacheForTest, type AgentsHighlights, type HighlightsItem } from "../../lib/agent-highlights";
import { setAgentGrouping } from "../../lib/sidebar-api";
import { patchAssistant, refresh, reset } from "../../lib/store";
import { resetHighlightsUnsupportedForTest, setHighlightsLoaderForTest, Sidebar } from "../shell/navigation/Sidebar";
import { offeredGroupings } from "../sidebar-grouping.testkit";

let host: HTMLDivElement;
let root: Root;

const flush = async (n = 8) => {
  for (let i = 0; i < n; i++) await act(async () => { await Promise.resolve(); });
};

const waitUntil = async (predicate: () => boolean, maxAttempts = 200) => {
  for (let i = 0; i < maxAttempts; i++) {
    if (predicate()) return;
    await act(async () => { await new Promise((r) => setTimeout(r, 10)); });
  }
  throw new Error("Timed out waiting for condition");
};

function makeItem(id: string, title: string, reasonCode: HighlightsItem["reason_code"], extra: Partial<HighlightsItem> = {}): HighlightsItem {
  return {
    machine_id: "m1",
    session_id: id,
    score: extra.score ?? 30,
    reason_code: reasonCode,
    reason_arg: extra.reason_arg ?? "",
    pinned: extra.pinned ?? false,
    last_opened_at: extra.last_opened_at,
    summary: extra.summary ?? {
      machine_id: "m1",
      session_id: id,
      started_by_persona: false,
      assistant: false,
      title,
      cwd: "/workspace/app",
      status: reasonCode === "needs_you" ? "blocked" : reasonCode === "working" ? "working" : "idle",
      state: reasonCode === "needs_you" ? "needs_you" : reasonCode === "working" ? "working" : "idle",
      updated_at: "2026-11-30T11:55:00Z",
      pending_interactions: reasonCode === "needs_you" ? 1 : 0,
      view: reasonCode === "needs_you"
        ? { phase: "needs_you", reason: { kind: "cards", n: 1 }, counted: true, rank: 0 }
        : reasonCode === "working"
          ? { phase: "working", reason: { kind: "turn" }, rank: 3 }
          : { phase: "idle", reason: { kind: "seen" }, rank: 8 },
    },
  };
}

function stubHub(opts: {
  agentsHighlights?: boolean;
  highlightsStatus?: number;
  highlightsBody?: () => AgentsHighlights;
  onHighlightsFetch?: () => void;
  sessions?: unknown[];
}) {
  vi.stubGlobal("fetch", vi.fn((url: string) => {
    const path = new URL(url, "http://fixture").pathname;
    if (path.endsWith("/agents/highlights")) {
      opts.onHighlightsFetch?.();
      const status = opts.highlightsStatus ?? 200;
      if (status !== 200) {
        return Promise.resolve(new Response(JSON.stringify({ error: "not found" }), { status, headers: { "Content-Type": "application/json" } }));
      }
      return Promise.resolve(new Response(JSON.stringify(opts.highlightsBody?.() ?? {
        mode: "rules",
        fallback_reason: "",
        generated_at: "2026-11-30T12:00:00Z",
        groups: [],
      }), { headers: { "Content-Type": "application/json" } }));
    }
    if (path.endsWith("/assistant")) {
      return Promise.resolve(new Response(JSON.stringify({
        manager: "assistant",
        agents_highlights: opts.agentsHighlights ?? false,
        conversations: [],
      }), { headers: { "Content-Type": "application/json" } }));
    }
    if (path.endsWith("/machines")) {
      return Promise.resolve(new Response(JSON.stringify({
        machines: [{ id: "m1", name: "Workstation", online: true }],
      }), { headers: { "Content-Type": "application/json" } }));
    }
    if (path.endsWith("/sessions")) {
      return Promise.resolve(new Response(JSON.stringify({ sessions: opts.sessions ?? [] }), { headers: { "Content-Type": "application/json" } }));
    }
    if (path.endsWith("/todos")) {
      return Promise.resolve(new Response(JSON.stringify({ todos: [] }), { headers: { "Content-Type": "application/json" } }));
    }
    return Promise.resolve(new Response(JSON.stringify({}), { headers: { "Content-Type": "application/json" } }));
  }));
}

beforeEach(() => {
  localStorage.clear();
  sessionStorage.clear();
  // The fallback/grouping coverage exercises the retained grouped list rather than the default chronological chat list.
  localStorage.setItem("persona.agentChatList", "0");
  reset();
  resetHighlightsCacheForTest();
  resetHighlightsUnsupportedForTest();
  setHighlightsLoaderForTest(null);
  setToken("highlights-fixture");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root?.unmount());
  host?.remove();
  reset();
  resetHighlightsCacheForTest();
  resetHighlightsUnsupportedForTest();
  setHighlightsLoaderForTest(null);
  setToken("");
  vi.unstubAllGlobals();
  localStorage.clear();
});

describe("Agents Highlights tab in Sidebar", () => {
  it("keeps the ordinary header without the old ⋯/sort, never auto-switches when Highlights is enabled, and keeps the catalog in the Highlights block menu", async () => {
    const fallbackSession = {
      machine_id: "m1", session_id: "s1", title: "Release notes", cwd: "/workspace/app",
      status: "idle", state: "idle", updated_at: "2026-11-30T11:55:00Z",
    };
    stubHub({ agentsHighlights: false, sessions: [fallbackSession] });
    localStorage.setItem("persona.agentGrouping", "machine");
    // The lossless fallback target after Highlights is switched off: the ordinary grouping chosen before it.
    localStorage.setItem("persona.agentPreviousGrouping", "machine");
    await act(() => refresh());
    act(() => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
    await flush();

    const agentsBlock = () => host.querySelector<HTMLElement>("[data-sidebar-agents]")!;
    // The simplified ordinary title row dropped the grouping ⋯ and the sort switch (owner 2026-12-11); the catalog and
    // sort live on the full Agents page now, while these grouped code paths stay reachable via chatList="0".
    const assertOrdinaryHeaderSimplified = () => {
      expect(agentsBlock().querySelector('[data-testid="agents-list-menu"]')).toBeNull();
      expect(agentsBlock().querySelector("[data-sidebar-sort-btn]")).toBeNull();
      expect(host.querySelector(`button[aria-label="${t("sidebar.list_menu")}"]`)).toBeNull();
    };

    // Highlights off: the stored choice is machine and the removed menu is absent; the machine tree draws the row.
    expect(localStorage.getItem("persona.agentGrouping")).toBe("machine");
    assertOrdinaryHeaderSimplified();
    await waitUntil(() => agentsBlock().textContent?.includes("Release notes") === true);

    // Enabling the Labs toggle adds Highlights to the catalog without switching away from "machine" or bringing the
    // ordinary header menu back.
    act(() => patchAssistant({ agents_highlights: true }));
    await flush();
    expect(localStorage.getItem("persona.agentGrouping")).toBe("machine");
    assertOrdinaryHeaderSimplified();

    // Choosing Highlights through the retained grouping state (the full Agents page writes the same key and bus)
    // remembers the choice and loads the lazy view.
    act(() => setAgentGrouping("highlights"));
    await waitUntil(() => host.querySelector("[data-agents-highlights]") !== null);
    expect(localStorage.getItem("persona.agentGrouping")).toBe("highlights");

    // The Highlights block keeps its own ⋯: its radio catalog lists Highlights first and checks Highlights.
    const offered = await offeredGroupings(host);
    expect(offered.labels).toEqual([
      t("lib-agent-groups.by_highlights"),
      t("lib-agent-groups.by_todo"),
      t("lib-agent-groups.by_machine"),
      t("lib-agent-groups.by_repo"),
      t("lib-agent-groups.by_project"),
      t("lib-agent-groups.by_state"),
    ]);
    expect(offered.checked).toBe(t("lib-agent-groups.by_highlights"));

    // Turning off Labs hides Highlights and falls back losslessly to the previous ordinary grouping (the machine tree).
    act(() => patchAssistant({ agents_highlights: false }));
    await waitUntil(() => host.querySelector("[data-agents-highlights]") === null);
    await flush();
    expect(agentsBlock().textContent).toContain("Release notes");
    assertOrdinaryHeaderSimplified();
  });

  it("renders three tiers, caps Focused at 10 with Show more/fewer, folds Recent quiet by default, and locks order on hover", async () => {
    const focusedItems = Array.from({ length: 12 }, (_, i) =>
      makeItem(`foc-${i + 1}`, `Focused Task ${i + 1}`, i === 0 ? "pinned" : "working", {
        pinned: i === 0,
        score: 80 - i,
      }),
    );
    let body: AgentsHighlights = {
      mode: "rules",
      fallback_reason: "",
      generated_at: "2026-11-30T12:00:00Z",
      groups: [
        { id: "needs_you", kind: "needs_you", title: "", default_folded: false, items: [makeItem("ny-1", "Approve Deploy", "needs_you", { score: 1000 })] },
        { id: "focused", kind: "focused", title: "", default_folded: false, items: focusedItems },
        { id: "recent_quiet", kind: "recent_quiet", title: "", default_folded: true, items: [makeItem("rq-1", "Old Notes", "recent_open", { score: 8.5, last_opened_at: "2026-11-29T12:00:00Z" })] },
      ],
    };
    let fetchCount = 0;
    let fakeNow = Date.now();
    const nowSpy = vi.spyOn(Date, "now").mockImplementation(() => fakeNow);
    try {
      stubHub({ agentsHighlights: true, highlightsBody: () => body, onHighlightsFetch: () => { fetchCount += 1; } });
      localStorage.setItem("persona.agentGrouping", "highlights");
      await act(() => refresh());
      act(() => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
      await waitUntil(() => host.querySelector('[data-highlights-group="needs_you"]') !== null);

      // FilterBar is hidden on Highlights tab.
      expect(host.querySelector('[aria-label="' + t("sidebar.quick_filters") + '"]')).toBeNull();

      // Tier 1: Needs you visible with Approve Deploy.
      const needsGroup = host.querySelector('[data-highlights-group="needs_you"]')!;
      expect(needsGroup.textContent).toContain("Approve Deploy");

      // Tier 2: Focused shows first 10 rows, displays the Highlights reason over generic "Seen", and offers "Show 2 more".
      const focusedGroup = host.querySelector('[data-highlights-group="focused"]')!;
      expect(focusedGroup.querySelectorAll("a[href]")).toHaveLength(10);
      expect(focusedGroup.querySelectorAll("a[href]")[0].textContent).toContain(t("agents-highlights.reason_pinned"));
      const expandBtn = focusedGroup.querySelector<HTMLButtonElement>("[data-highlights-expand] button")!;
      expect(expandBtn.textContent).toContain(t("agents-highlights.show_more", { count: 2 }));
      act(() => expandBtn.click());
      await flush();
      expect(focusedGroup.querySelectorAll("a[href]")).toHaveLength(12);

      // Tier 3: Recent quiet starts folded (heading collapsed, children not visible until expanded).
      const recentHeading = [...host.querySelectorAll<HTMLButtonElement>("[data-sidebar-group-heading] button[aria-expanded]")]
        .find((b) => b.textContent?.includes(t("agents-highlights.tier_recent_quiet")));
      expect(recentHeading).toBeDefined();
      expect(recentHeading!.getAttribute("aria-expanded")).toBe("false");
      const recentBefore = host.querySelector('[data-highlights-group="recent_quiet"]');
      expect(recentBefore === null || recentBefore.closest("[inert]") !== null).toBe(true);
      act(() => recentHeading!.click());
      await flush();
      expect(recentHeading!.getAttribute("aria-expanded")).toBe("true");
      expect(host.querySelector('[data-highlights-group="recent_quiet"]')?.textContent).toContain("Old Notes");

      // Hovering inside the sidebar freezes row order even when a newer server ranking arrives.
      const sidebarRoot = host.querySelector<HTMLElement>("[data-sidebar-root]")!;
      act(() => { sidebarRoot.dispatchEvent(new MouseEvent("pointerenter")); });
      const firstFocusedBefore = focusedGroup.querySelectorAll("a[href]")[0].textContent;
      body = {
        ...body,
        groups: [
          body.groups[0],
          { ...body.groups[1], items: [...focusedItems].reverse() },
          body.groups[2],
        ],
      };
      fakeNow += 6_000;
      act(() => { document.dispatchEvent(new Event("visibilitychange")); });
      await waitUntil(() => fetchCount >= 2);
      expect(focusedGroup.querySelectorAll("a[href]")[0].textContent).toBe(firstFocusedBefore);

      // Leaving the sidebar applies the refreshed order.
      act(() => { sidebarRoot.dispatchEvent(new MouseEvent("pointerleave")); });
      await flush();
      expect(focusedGroup.querySelectorAll("a[href]")[0].textContent).toContain("Focused Task 12");
    } finally {
      nowSpy.mockRestore();
    }
  });

  it("shows empty state CTA and falls back cleanly when an older hub returns 404", async () => {
    stubHub({ agentsHighlights: true, highlightsStatus: 200 });
    localStorage.setItem("persona.agentPreviousGrouping", "space");
    localStorage.setItem("persona.agentGrouping", "highlights");
    await act(() => refresh());
    act(() => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
    await waitUntil(() => host.querySelector("[data-highlights-view-all]") !== null);

    const viewAll = host.querySelector<HTMLButtonElement>("[data-highlights-view-all]")!;
    expect(viewAll).not.toBeNull();
    expect(viewAll.textContent).toBe(t("agents-highlights.view_all_agents"));
    act(() => viewAll.click());
    await flush();
    expect(localStorage.getItem("persona.agentGrouping")).toBe("space");

    // Now test 404 fallback on an older hub.
    act(() => root.unmount());
    resetHighlightsCacheForTest();
    resetHighlightsUnsupportedForTest();
    stubHub({ agentsHighlights: true, highlightsStatus: 404 });
    localStorage.setItem("persona.agentPreviousGrouping", "machine");
    localStorage.setItem("persona.agentGrouping", "highlights");
    root = createRoot(host);
    await act(() => refresh());
    act(() => root.render(<Sidebar route={{ name: "home" }} onSearch={() => {}} onNewAgent={() => {}} />));
    await waitUntil(() => localStorage.getItem("persona.agentGrouping") === "machine");

    expect(host.querySelector("[data-agents-highlights]")).toBeNull();
    expect(localStorage.getItem("persona.agentGrouping")).toBe("machine");
    expect(localStorage.getItem("persona.agentPreviousGrouping")).toBe("machine");
    // The fallback is an ordinary grouping, but the simplified sidebar's ordinary header no longer hosts the ⋯ catalog
    // (owner 2026-12-11); the older hub's no-Highlights catalog is now reached from the full Agents page, so here the
    // removed menu and sort stay absent while the stored fallback is machine.
    const fallbackBlock = host.querySelector<HTMLElement>("[data-sidebar-agents]")!;
    expect(fallbackBlock.querySelector('[data-testid="agents-list-menu"]')).toBeNull();
    expect(fallbackBlock.querySelector("[data-sidebar-sort-btn]")).toBeNull();
    expect(host.querySelector(`button[aria-label="${t("sidebar.list_menu")}"]`)).toBeNull();
  });
});
