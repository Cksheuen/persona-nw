import { useEffect, useSyncExternalStore } from "react";
import type { AgentSession } from "../lib/agents";
import { subscribeRoute } from "../lib/router";
import type { draftLine } from "../lib/row-line";
import type { Session } from "../lib/types";
import { publicPlacementsSnapshot, usePublicUIPlacements } from "../lib/ui-placements-client";
import { NARROW, useMedia } from "../lib/viewport";
import { isContextKey } from "../ui/menu-model";
import { lazyOverlay } from "./LazyOverlay";
import { projectSidebarConversations } from "./sidebar-placements";

export type RowHoverDetail = { title: string } & (
  | {
      session: Session; titleDetail?: string; draft?: ReturnType<typeof draftLine>; working?: boolean; tab?: string; directionId?: string;
      /** The Agents chat-list row is one line by default: its project/error/stall/source details live in this card. */
      agentList?: boolean;
      /** The row's tiny red error mark (an active error other than needs-you); the card repeats the status line. */
      error?: boolean;
      /** The actual failure sentence behind the error mark, when the hub or the session carries one. */
      errorReason?: string;
    }
  | { agent: AgentSession }
);
export type RowHover = { row: HTMLElement; sidebar: HTMLElement; detail: RowHoverDetail };

const Card = lazyOverlay(() => import("./SidebarRowHoverCard").then((m) => m.default));
const listeners = new Set<() => void>();
let open: RowHover | null = null;
let anchor: HTMLElement | null = null;
let stop: (() => void) | undefined;

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}
const snapshot = () => open;

/** Closes the card (and one about to open): an overlay opening beside the rows (ConversationGroupEditor). */
export function dismissRowHover() {
  dismiss();
}

function dismiss() {
  stop?.();
  stop = undefined;
  anchor = null;
  if (!open) return;
  open = null;
  listeners.forEach((listener) => listener());
}

export function sidebarRowHover(read: () => RowHoverDetail) {
  // Pointer and keyboard share the same dwell, guards and card; only the pointer path adds the hover-capable media
  // check (the task's keyboard path must open for :focus-visible even on a touch-only or mouse-less machine).
  const arm = (row: HTMLElement, pointer: boolean) => {
    // The same row is already arming or open (a pointer pass followed by keyboard focus, or a repeated enter): keep its
    // dwell and card instead of dismissing and restarting the timer.
    if (anchor === row) return;
    const sidebar = row.closest<HTMLElement>("[data-sidebar-root]");
    if (!sidebar || sidebar.dataset.sidebarHoverCard === "off") return;
    const formFactor = window.matchMedia?.(NARROW)?.matches ? "compact" : "regular";
    if (!projectSidebarConversations(publicPlacementsSnapshot(), formFactor).showHoverCard) return;
    const media = pointer ? window.matchMedia?.("(hover: hover) and (pointer: fine)") : undefined;
    if (pointer && !media?.matches) return;
    dismiss();
    anchor = row;

    const controller = new AbortController();
    const { signal } = controller;
    const capture = { capture: true, signal };
    for (const event of ["pointerdown", "click", "contextmenu"]) window.addEventListener(event, dismiss, capture);
    sidebar.addEventListener("scroll", dismiss, capture);
    window.addEventListener("resize", dismiss, { signal });
    window.addEventListener("keydown", (event) => {
      if (event.key === "Escape" || isContextKey(event)) dismiss();
    }, capture);
    media?.addEventListener("change", dismiss, { signal });
    const unroute = subscribeRoute(dismiss);
    const timer = window.setTimeout(() => {
      // not over a group's editor beside the rows (#25940), which may have opened after the focus/pointer came in
      if (!row.isConnected || (media && !media.matches) || document.querySelector("[data-conversation-group-editor]")) return dismiss();
      open = { row, sidebar, detail: read() };
      listeners.forEach((listener) => listener());
    }, 250);
    stop = () => {
      window.clearTimeout(timer);
      controller.abort();
      unroute();
    };
  };
  return {
    onPointerEnter(e: React.PointerEvent<HTMLElement>) {
      const row = e.currentTarget;
      if (e.pointerType === "touch" || e.buttons) return;
      arm(row, true);
    },
    onPointerLeave(e: React.PointerEvent<HTMLElement>) {
      // a keyboard-opened card survives the pointer sweeping across the row while the row keeps focus-visible
      const row = e.currentTarget;
      if (typeof row.matches === "function" && row.matches(":focus-visible")) return;
      if (anchor === row) dismiss();
    },
    // Keyboard focus reaches the card too: a row Tabbed to gets the same details without a mouse. A click-focused link
    // does not match :focus-visible, so mouse focus never opens it here (the pointer path already did on hover).
    onFocus(e: React.FocusEvent<HTMLElement>) {
      const row = e.currentTarget;
      if (typeof row.matches === "function" && !row.matches(":focus-visible")) return;
      arm(row, false);
    },
    onBlur(e: React.FocusEvent<HTMLElement>) {
      // moving to a focusable descendant keeps the card. The pin/⋯ buttons are siblings of the link inside the row
      // wrapper, so the wrapper (the link's parent) is the containment scope, not the link itself.
      const next = e.relatedTarget as Node | null;
      const scope = e.currentTarget.parentElement ?? e.currentTarget;
      if (next && scope.contains(next)) return;
      if (anchor === e.currentTarget) dismiss();
    },
  };
}

/** The only hover subscriber. The lazy import runs after a dwell leaves an open card. */
export function SidebarRowHoverHost() {
  const hover = useSyncExternalStore(subscribe, snapshot, () => null);
  const placements = usePublicUIPlacements();
  const narrow = useMedia(NARROW);
  const enabled = projectSidebarConversations(placements, narrow ? "compact" : "regular").showHoverCard;
  useEffect(() => {
    if (!enabled) dismiss();
  }, [enabled]);
  useEffect(() => dismiss, []);
  return enabled && hover ? <Card hover={hover} onClose={dismiss} /> : null;
}
