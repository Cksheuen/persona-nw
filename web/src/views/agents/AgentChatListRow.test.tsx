// @vitest-environment jsdom
import { act, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { when, whenExact } from "../../lib/format";
import { getAgentListFilters, resetAgentListFilters } from "../../lib/agent-list-filters";
import { getState, putTodo, reset } from "../../lib/store";
import type { Machine, Session } from "../../lib/types";
import { AgentChatListRow } from "./AgentChatListControls";
import { SidebarRowHoverHost } from "../SidebarRowHover";

vi.hoisted(() => {
  const g = globalThis as Record<string, unknown>;
  g.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
});

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const machines: Machine[] = [{ id: "mac", name: "Mac Studio", online: true }];

// A session carrying every detail the old three-line row showed: machine, project, tab, model, harness, error and a stall.
const rich: Session = {
  machine_id: "mac",
  session_id: "s2",
  title: "Fix WebSocket Reconnect",
  cwd: "/workspace/orca",
  repo_root: "/workspace/orca",
  status: "working",
  state: "working",
  agent: "codex",
  model: "gpt-5",
  updated_at: "2026-11-09T11:00:00Z",
  last_text: "Socket closed unexpectedly, retrying the reconnect loop.",
  asks: "Should we retry after 5 seconds?",
  turn_error: "Socket closed unexpectedly",
  slot_id: "w1:t2",
  slot_name: "Release Review",
  pane_id: "w1:p1",
  background_working: true,
  background_stalled_since: new Date(2026, 9, 24, 9, 0).toISOString(),
  todo: { id: "task-1", title: "Review the design" },
};

const sourceChat: Session = {
  machine_id: "mac",
  session_id: "chat",
  title: "Travel planning with the family",
  cwd: "/workspace/travel",
  assistant: true,
  status: "idle",
  state: "idle",
};

let root: Root;
let host: HTMLDivElement;

const card = () => document.querySelector<HTMLElement>("[data-sidebar-row-hover-card]");
const row = () => host.querySelector<HTMLAnchorElement>('aside a[href="/s/mac/s2"]')!;

function metadata() {
  const pairs: [string, string][] = [...(card()?.querySelectorAll("dt") ?? [])].map((label) => [
    label.textContent ?? "",
    label.nextElementSibling?.textContent ?? "",
  ]);
  return Object.fromEntries(pairs);
}

function renderRow(node: ReactNode = <AgentChatListRow {...props(rich)} />) {
  act(() => root.render(<>
    <aside data-sidebar-root><div data-sidebar-rows>{node}</div></aside>
    <SidebarRowHoverHost />
  </>));
  return row();
}

function props(s: Session) {
  return {
    s,
    k: "mac/s2",
    reg: () => () => {},
    hover: () => {},
    active: false,
    to: { name: "session", mid: "mac", sid: s.session_id } as const,
    go: () => (e: React.MouseEvent) => e.preventDefault(),
    pinned: false,
    mutes: { spaces: [], sessions: [] },
    filters: { ...getAgentListFilters(), query: "" },
    ctx: { machines, pins: { spaces: [], sessions: [] }, interactions: [], now: Date.now() },
  };
}

function enter(el: HTMLElement) {
  act(() => el.dispatchEvent(new PointerEvent("pointerover", { pointerType: "mouse", bubbles: true, relatedTarget: document.body })));
}

/**
 * Focus the row while emulating the browser's :focus-visible classification. jsdom's own heuristic is stateful and
 * drifts after synthetic key events, so the modality is set at the one boundary our code reads.
 */
function keyboardFocus(el: HTMLElement, focusVisible = true) {
  const originalMatches = el.matches.bind(el);
  vi.spyOn(el, "matches").mockImplementation((selector: string) =>
    selector === ":focus-visible" ? focusVisible : originalMatches(selector),
  );
  act(() => el.focus());
}

async function dwell(ms = 250) {
  await act(async () => { vi.advanceTimersByTime(ms); });
  await act(async () => { await vi.dynamicImportSettled(); });
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.setSystemTime(new Date(2026, 10, 25, 11, 15));
  localStorage.clear();
  reset();
  resetAgentListFilters();
  Object.assign(getState(), {
    loaded: true,
    machines,
    sessions: { mac: [rich, sourceChat] },
    todosLoaded: true,
  });
  // the to-do was opened from the other conversation "chat"
  putTodo({ id: "task-1", title: "Review the design", origin: "chat", created_at: "", updated_at: "" }, true);
  vi.stubGlobal("matchMedia", (media: string) => ({ matches: true, media, addEventListener() {}, removeEventListener() {} }));
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("fetch", vi.fn(async () => new Response("{}", { headers: { "Content-Type": "application/json" } })));
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    return { top: 120, right: 284, height: 32 } as DOMRect;
  });
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  reset();
  resetAgentListFilters();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("AgentChatListRow light one-line row (round 3)", () => {
  it("renders one line: mark, title and <When> time; chips stay out and the preview is touch-only", () => {
    const el = renderRow();
    expect(el.querySelector('[data-testid="agent-chatlist-chips"]')).toBeNull();
    expect(el.querySelector('[data-testid="agent-evidence-snippet"]')).toBeNull();
    expect(el.textContent).toContain("Fix WebSocket Reconnect");
    const time = el.querySelector("time[dateTime]");
    expect(time?.getAttribute("dateTime")).toBe("2026-11-09T11:00:00Z");
    // the same <When> as SessionRow: the relative words are aria-hidden, the exact time is the sr-only label
    expect(time?.querySelector("[aria-hidden]")?.textContent).toBe(when("2026-11-09T11:00:00Z"));
    expect(time?.querySelector(".sr-only")?.textContent).toBe(whenExact("2026-11-09T11:00:00Z"));
    // the status preview is not a resting desktop line: it exists only in a hover:none-only second line
    const touchLine = el.querySelector('[data-testid="agent-touch-preview-line"]');
    expect(touchLine).not.toBeNull();
    expect(touchLine?.className).toContain("hidden");
    expect(touchLine?.className).toContain("[@media(hover:none)]:block");
    // the removed resting details stay out of the visible desktop row's other content
    expect(el.textContent).not.toContain("Should we retry after 5 seconds?");
    expect(el.textContent).not.toContain("Mac Studio");
    expect(el.textContent).not.toContain("orca");
    expect(el.textContent).not.toContain("Release Review");
  });

  it("keeps the evidence snippet as a second line in search mode", () => {
    const search = { ...props(rich), filters: { ...getAgentListFilters(), query: "Reconnect" } };
    const el = renderRow(<AgentChatListRow {...search} />);
    const snippet = el.querySelector('[data-testid="agent-evidence-snippet"]');
    expect(snippet).not.toBeNull();
    expect(snippet?.textContent).toMatch(/reconnect/i);
    // the row stays compact otherwise: no chip wrap
    expect(el.querySelector('[data-testid="agent-chatlist-chips"]')).toBeNull();
  });

  it("opens the hover card on keyboard focus-visible and closes on Escape", async () => {
    const el = renderRow();
    keyboardFocus(el, true);
    expect(el.matches).toHaveBeenCalledWith(":focus-visible");
    await dwell();
    expect(card()).not.toBeNull();
    expect(card()?.textContent).toContain("Fix WebSocket Reconnect");

    act(() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" })));
    expect(card()).toBeNull();
  });

  it("closes the keyboard-opened hover card on blur", async () => {
    const el = renderRow();
    keyboardFocus(el, true);
    await dwell();
    expect(card()).not.toBeNull();

    await act(async () => { el.blur(); });
    expect(card()).toBeNull();
  });

  it("does not open the card for a focus that is not :focus-visible (mouse click)", async () => {
    const el = renderRow();
    keyboardFocus(el, false);
    await dwell();
    expect(card()).toBeNull();
  });

  it("moves every removed detail into the hover card: project, error, stall, source conversation, machine, tab, model", async () => {
    const el = renderRow();
    // the tiny red error mark stays on the row before the time, with the actual reason as its title and accessible label
    const errorMark = el.querySelector<HTMLElement>('[title="Socket closed unexpectedly"]');
    expect(errorMark).not.toBeNull();
    expect(errorMark?.querySelector(".sr-only")?.textContent).toBe("Socket closed unexpectedly");
    enter(el);
    await dwell();
    expect(card()).not.toBeNull();

    const meta = metadata();
    expect(meta[t("sidebar-row-hover.computer")]).toBe("Mac Studio");
    expect(meta[t("sidebar-row-hover.workspace")]).toBe("/workspace/orca");
    // item 9: "orca" is the workspace path's own basename, so the redundant Project line is hidden
    expect(meta).not.toHaveProperty(t("sidebar-row-hover.project"));
    // the error line carries the known reason, not just the generic label
    expect(meta[t("sidebar-row-hover.error")]).toBe("Socket closed unexpectedly");
    // the tab and its source share the combined line
    expect(Object.keys(meta).some((label) => label.startsWith(t("sidebar-row-hover.tab")) && meta[label]?.includes("Release Review"))).toBe(true);
    expect(card()?.textContent).toContain("Release Review");
    // harness and model survive as chips
    expect(card()?.textContent).toMatch(/Codex/);
    expect(card()?.textContent).toMatch(/gpt-5/i);
    // the background stall hint renders under the preview
    expect(card()?.querySelector("[data-bg-stalled]")).not.toBeNull();
    // the to-do's origin conversation resolves to the seeded chat title
    expect(meta[t("sidebar-row-hover.source")]).toBe(t("sidebar.source_from", { name: "Travel planning with the family" }));
  });

  it("hides the project line when the project name equals the workspace text", async () => {
    // a relative cwd whose base name is the whole workspace text: project and workspace resolve to the same label
    const same = { ...rich, repo_root: undefined, cwd: "orca" };
    const el = renderRow(<AgentChatListRow {...props(same)} />);
    enter(el);
    await dwell();
    expect(metadata()[t("sidebar-row-hover.workspace")]).toBe("orca");
    expect(metadata()).not.toHaveProperty(t("sidebar-row-hover.project"));
  });

  it("shows the project line when it differs from the workspace path's basename", async () => {
    // the repo root is the project, but the session runs in a nested package folder whose basename is the workspace
    const nested = { ...rich, repo_root: "/workspace/orca", cwd: "/workspace/orca/apps/web" };
    const el = renderRow(<AgentChatListRow {...props(nested)} />);
    enter(el);
    await dwell();
    const meta = metadata();
    expect(meta[t("sidebar-row-hover.workspace")]).toBe("/workspace/orca/apps/web");
    expect(meta[t("sidebar-row-hover.project")]).toBe("orca");
  });

  it("falls back to the generic error label when no reason text exists", async () => {
    // a whitespace-only turn error still flags the row, but yields no usable sentence for the label
    const unknown = { ...rich, turn_error: "   ", failure_reason: undefined, start_error: undefined, attention_reason: undefined };
    const el = renderRow(<AgentChatListRow {...props(unknown)} />);
    const mark = el.querySelector<HTMLElement>(`[title="${t("sidebar-row-hover.error")}"]`);
    expect(mark).not.toBeNull();
    expect(mark?.querySelector(".sr-only")?.textContent).toBe(t("sidebar-row-hover.error"));
    enter(el);
    await dwell();
    expect(metadata()[t("sidebar-row-hover.error")]).toBe(t("sidebar-row-hover.error"));
  });

  it("does not dismiss and re-arm when focus-visible joins a row already arming from the pointer", async () => {
    const el = renderRow();
    enter(el);
    await act(async () => { vi.advanceTimersByTime(200); });
    keyboardFocus(el, true);
    // the original pointer dwell is still running: the card opens at 250 ms, not 250 ms after the focus event
    await act(async () => { vi.advanceTimersByTime(50); });
    await act(async () => { await vi.dynamicImportSettled(); });
    expect(card()).not.toBeNull();
  });

  it("keeps a keyboard-opened card when the pointer leaves the row while it is focus-visible", async () => {
    const el = renderRow();
    keyboardFocus(el, true);
    await dwell();
    expect(card()).not.toBeNull();
    act(() => el.dispatchEvent(new PointerEvent("pointerout", { pointerType: "mouse", bubbles: true, relatedTarget: document.body })));
    expect(card()).not.toBeNull();
  });

  it("keeps the card when focus moves from the link to its own pin button", async () => {
    const el = renderRow();
    keyboardFocus(el, true);
    await dwell();
    expect(card()).not.toBeNull();
    const pin = host.querySelector<HTMLButtonElement>('[data-testid="agent-row-pin-button"]');
    expect(pin).not.toBeNull();
    act(() => el.dispatchEvent(new FocusEvent("focusout", { bubbles: true, relatedTarget: pin })));
    expect(card()).not.toBeNull();
  });

  it("on touch renders the preview as a hover:none-only line and keeps the time cluster visible with room for the buttons", () => {
    const el = renderRow(<AgentChatListRow {...props(rich)} onMenu={() => {}} />);
    const touchLine = el.querySelector('[data-testid="agent-touch-preview-line"]');
    expect(touchLine).not.toBeNull();
    expect(touchLine?.className).toContain("hidden");
    expect(touchLine?.className).toContain("[@media(hover:none)]:block");
    expect(touchLine?.textContent).toContain("Socket closed unexpectedly, retrying");

    const cluster = el.querySelector("time[dateTime]")?.parentElement;
    expect(cluster?.className).not.toContain("[@media(hover:none)]:invisible");
    // both pin and ⋯ are present: the cluster reserves 56 px and the link pads the touch end by 56 px
    expect(cluster?.className).toContain("min-w-[56px]");
    expect(cluster?.className).toContain("justify-end");
    expect(el.className).toContain("[@media(hover:none)]:pr-14");
    // the pin button lives in the row wrapper, a sibling of the link
    expect(host.querySelector('[data-testid="agent-row-pin-button"]')).not.toBeNull();
  });

  it("reserves the narrower one-button width when only the pin action is shown", () => {
    const el = renderRow();
    const cluster = el.querySelector("time[dateTime]")?.parentElement;
    expect(cluster?.className).toContain("min-w-[30px]");
    expect(el.className).toContain("[@media(hover:none)]:pr-[30px]");
  });
});
