// @vitest-environment jsdom
// UI tests for the collapsible square avatar stage above the chat transcript and the persisted Show avatar toggle.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ChatStageContext } from "../../../core/ChatSlots";
import enVoice from "../../../i18n/locales/en/voice.json";
import jaVoice from "../../../i18n/locales/ja/voice.json";
import zhVoice from "../../../i18n/locales/zh-Hans/voice.json";
import { AVATAR_ENABLED_KEY, readAvatarEnabled, writeAvatarEnabled } from "../avatar";
import { VoiceAvatarStage } from "./VoiceAvatarStage";
import { VoiceBar } from "./VoiceBar";

const snap = vi.hoisted(() => ({ value: null as Record<string, unknown> | null }));
vi.mock("../calls", () => ({
  useVoiceSnapshot: () => snap.value,
  voiceCalls: { end: vi.fn() },
}));

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let host: HTMLDivElement;
let stageHost: HTMLDivElement;
let root: Root;
let reducedMotion = false;
let narrowScreen = false;
const mqListeners = new Map<string, Set<() => void>>();

function setReducedMotion(on: boolean) {
  reducedMotion = on;
  for (const [q, fns] of mqListeners) {
    if (q.includes("prefers-reduced-motion")) fns.forEach((fn) => fn());
  }
}

function setNarrowScreen(on: boolean) {
  narrowScreen = on;
  for (const [q, fns] of mqListeners) {
    if (q.includes("max-width: 1023px")) fns.forEach((fn) => fn());
  }
}

beforeEach(() => {
  reducedMotion = false;
  narrowScreen = false;
  mqListeners.clear();
  document.documentElement.removeAttribute("data-kb");
  host = document.createElement("div");
  stageHost = document.createElement("div");
  document.body.append(stageHost, host);
  root = createRoot(host);
  Object.defineProperty(window, "matchMedia", {
    writable: true,
    configurable: true,
    value: (query: string) => ({
      get matches() {
        return query.includes("prefers-reduced-motion")
          ? reducedMotion
          : query.includes("max-width: 1023px")
            ? narrowScreen
            : false;
      },
      media: query,
      addEventListener: (_: string, fn: () => void) => {
        let set = mqListeners.get(query);
        if (!set) mqListeners.set(query, (set = new Set()));
        set.add(fn);
      },
      removeEventListener: (_: string, fn: () => void) => {
        mqListeners.get(query)?.delete(fn);
      },
    }),
  });
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  stageHost.remove();
  document.documentElement.removeAttribute("data-kb");
});

function makeCall() {
  return {
    extensionID: "voice",
    setAvatarSurface: vi.fn(),
    refreshAvatarVisibility: vi.fn(),
    setAvatarEnabled: vi.fn(),
    interruptSpeech: vi.fn(),
    levels: () => ({ input: 0, output: 0 }),
    cue: vi.fn(),
  };
}

describe("VoiceAvatarStage", () => {
  it("renders nothing on older hubs or when avatar is not negotiated", () => {
    snap.value = { avatarNegotiated: false, avatarState: "off", avatarShowing: false, avatarEnabled: true };
    const call = makeCall();
    act(() => {
      root.render(
        <ChatStageContext.Provider value={{ host: stageHost, visible: true }}>
          <VoiceAvatarStage call={call as never} phase="listening" statusText="Listening" />
        </ChatStageContext.Provider>,
      );
    });
    expect(stageHost.querySelector('[data-testid="voice-avatar-stage"]')).toBeNull();
    expect(call.setAvatarSurface).toHaveBeenLastCalledWith("main", false, null, null);
  });

  it("renders a collapsible square stage with role=img canvas, aria-expanded, decorative orb, and cross-fades orb <-> video in place", () => {
    snap.value = { avatarNegotiated: true, avatarState: "live", avatarShowing: false, avatarEnabled: true };
    const call = makeCall();
    const render = () =>
      root.render(
        <ChatStageContext.Provider value={{ host: stageHost, visible: true }}>
          <VoiceAvatarStage call={call as never} phase="speaking" statusText="Speaking" />
        </ChatStageContext.Provider>,
      );
    act(render);

    const stage = stageHost.querySelector('[data-testid="voice-avatar-stage"]')!;
    expect(stage).not.toBeNull();
    expect(stage.getAttribute("data-avatar-showing")).toBe("false");
    expect(stageHost.querySelector('[data-testid="voice-avatar-fallback"]')?.className).toContain("opacity-100");
    // Expanded fallback stays focused on the centered orb without duplicating VoiceBar's status text.
    expect(stageHost.querySelector('[data-testid="voice-avatar-fallback"]')?.textContent).toBe("");
    // Stage's fallback orb is decorative (a span, never a button) so only VoiceBar exposes the "Interrupt the voice" button.
    const stageOrb = stageHost.querySelector('[data-testid="voice-orb"]')!;
    expect(stageOrb.tagName).toBe("SPAN");
    expect(stageHost.querySelector('button[aria-label]')).toBe(stageHost.querySelector('[data-testid="voice-avatar-collapse"]'));
    const canvas = stageHost.querySelector('[data-testid="voice-avatar-canvas"]')!;
    expect(canvas.getAttribute("role")).toBe("img");
    expect(canvas.getAttribute("aria-hidden")).toBe("true");
    expect(canvas.className).toContain("opacity-0");
    expect(stageHost.querySelector('[data-testid="voice-avatar-collapse"]')?.getAttribute("aria-expanded")).toBe("true");
    expect(call.setAvatarSurface).toHaveBeenLastCalledWith("main", true, expect.any(HTMLCanvasElement), window);

    // Once frames show, the canvas fades to opacity-100 (visible to screen readers) and the orb fades to opacity-0 inside the same square frame.
    snap.value = { avatarNegotiated: true, avatarState: "live", avatarShowing: true, avatarEnabled: true };
    act(render);
    expect(stageHost.querySelector('[data-testid="voice-avatar-stage"]')?.getAttribute("data-avatar-showing")).toBe("true");
    expect(stageHost.querySelector('[data-testid="voice-avatar-canvas"]')?.className).toContain("opacity-100");
    expect(stageHost.querySelector('[data-testid="voice-avatar-canvas"]')?.getAttribute("aria-hidden")).toBeNull();
    expect(stageHost.querySelector('[data-testid="voice-avatar-fallback"]')?.className).toContain("opacity-0");

    // Collapsing hides the video stage, keeps aria-expanded=false on expand, and marks surface invisible so `/avatar/ws` closes.
    act(() => (stageHost.querySelector('[data-testid="voice-avatar-collapse"]') as HTMLElement).click());
    expect(stageHost.querySelector('[data-testid="voice-avatar-stage"]')).toBeNull();
    expect(stageHost.querySelector('[data-testid="voice-avatar-collapsed"]')).not.toBeNull();
    expect(stageHost.querySelector('[data-testid="voice-avatar-expand"]')?.getAttribute("aria-expanded")).toBe("false");
    expect(call.setAvatarSurface).toHaveBeenLastCalledWith("main", false, null, null);

    // Expanding restores the stage and surface visibility.
    act(() => (stageHost.querySelector('[data-testid="voice-avatar-expand"]') as HTMLElement).click());
    expect(stageHost.querySelector('[data-testid="voice-avatar-stage"]')).not.toBeNull();
    expect(call.setAvatarSurface).toHaveBeenLastCalledWith("main", true, expect.any(HTMLCanvasElement), window);
  });

  it("keeps the stage mounted with the orb inside when avatar goes off (no layout jump), removing it only for user choices", () => {
    const call = makeCall();
    // Avatar goes off mid-call (lost, no_video, paused on hold/wake): stage stays mounted showing the orb.
    snap.value = { avatarNegotiated: true, avatarState: "off", avatarShowing: false, avatarEnabled: true };
    act(() => {
      root.render(
        <ChatStageContext.Provider value={{ host: stageHost, visible: true }}>
          <VoiceAvatarStage call={call as never} phase="listening" statusText="Listening" />
        </ChatStageContext.Provider>,
      );
    });
    const stage = stageHost.querySelector('[data-testid="voice-avatar-stage"]');
    expect(stage).not.toBeNull();
    expect(stage?.getAttribute("data-avatar-state")).toBe("off");
    expect(stage?.getAttribute("data-avatar-showing")).toBe("false");
    expect(stageHost.querySelector('[data-testid="voice-avatar-fallback"]')?.className).toContain("opacity-100");

    // User enables prefers-reduced-motion -> stage is removed immediately.
    snap.value = { avatarNegotiated: true, avatarState: "live", avatarShowing: true, avatarEnabled: true };
    act(() => {
      setReducedMotion(true);
      root.render(
        <ChatStageContext.Provider value={{ host: stageHost, visible: true }}>
          <VoiceAvatarStage call={call as never} phase="speaking" statusText="Speaking" />
        </ChatStageContext.Provider>,
      );
    });
    expect(stageHost.querySelector('[data-testid="voice-avatar-stage"]')).toBeNull();
    expect(call.setAvatarSurface).toHaveBeenLastCalledWith("main", false, null, null);
    expect(call.refreshAvatarVisibility).toHaveBeenCalled();

    // User toggles Show avatar off -> stage is removed.
    snap.value = { avatarNegotiated: true, avatarState: "live", avatarShowing: false, avatarEnabled: false };
    act(() => {
      setReducedMotion(false);
      root.render(
        <ChatStageContext.Provider value={{ host: stageHost, visible: true }}>
          <VoiceAvatarStage call={call as never} phase="listening" statusText="Listening" />
        </ChatStageContext.Provider>,
      );
    });
    expect(stageHost.querySelector('[data-testid="voice-avatar-stage"]')).toBeNull();
  });

  it("shows the avatar's poster instead of the orb, fades the tile's lower edge into the page, and keeps a still poster under reduced motion", () => {
    const call = makeCall();
    const base = { avatarNegotiated: true, avatarState: "starting", avatarShowing: false, avatarEnabled: true };
    const render = (phase: "listening" | "speaking" = "listening") =>
      act(() => {
        root.render(
          <ChatStageContext.Provider value={{ host: stageHost, visible: true }}>
            <VoiceAvatarStage call={call as never} phase={phase} statusText="Listening" />
          </ChatStageContext.Provider>,
        );
      });
    const q = (id: string) => stageHost.querySelector(`[data-testid="${id}"]`) as HTMLElement | null;

    // The poster is known but its picture is still loading: the tile's plain backdrop, never the orb.
    snap.value = { ...base, avatarPosterState: "loading", avatarPoster: null, avatarBackdrop: null };
    render();
    const stage = q("voice-avatar-stage")!;
    expect(stage.getAttribute("data-avatar-poster")).toBe("loading");
    // No band behind the tile: the stage sits on the page itself, with no rule under it.
    expect(stage.className).toContain("bg-page");
    expect(stage.className).not.toContain("border-b");
    expect(stage.className).not.toContain("bg-canvas");
    expect(q("voice-avatar-fallback")!.className).toContain("opacity-0");
    expect(q("voice-avatar-fallback")!.getAttribute("aria-hidden")).toBe("true");
    expect(q("voice-avatar-poster")).toBeNull();
    expect(q("voice-avatar-frame")!.className).toContain("rounded-stage");
    expect(q("voice-avatar-frame")!.className).not.toContain("border-line");

    // Ready: the poster fills the frame, and the tile takes the avatar's backdrop colour behind it.
    snap.value = { ...base, avatarPosterState: "ready", avatarPoster: "blob:p1", avatarBackdrop: "rgb(0, 160, 170)" };
    render();
    const poster = q("voice-avatar-poster") as HTMLImageElement;
    expect(poster.getAttribute("src")).toBe("blob:p1");
    expect(poster.getAttribute("alt")).toBeTruthy(); // the same label as the video canvas
    expect(poster.getAttribute("aria-hidden")).toBeNull();
    expect(poster.className).toContain("object-contain");
    expect(q("voice-avatar-fallback")!.className).toContain("opacity-0");
    expect(q("voice-avatar-frame")!.style.backgroundColor).toBe("rgb(0, 160, 170)");
    // The picture's tile dissolves into the page at its bottom; no lift that would draw the edge again.
    expect(q("voice-avatar-frame")!.className).toContain("avatar-tile-fade");
    expect(q("voice-avatar-frame")!.className).not.toContain("shadow-raised");

    // Video shows over it: the poster stays beneath (hidden from screen readers), the tile still dissolves at its bottom.
    snap.value = { ...base, avatarState: "live", avatarShowing: true, avatarPosterState: "ready", avatarPoster: "blob:p1", avatarBackdrop: "rgb(0, 160, 170)" };
    render("speaking");
    expect(q("voice-avatar-poster")!.getAttribute("aria-hidden")).toBe("true");
    expect(q("voice-avatar-canvas")!.className).toContain("opacity-100");
    expect(q("voice-avatar-frame")!.className).toContain("avatar-tile-fade");

    // A poster that did not load: the orb, as without one.
    snap.value = { ...base, avatarState: "off", avatarPosterState: "failed", avatarPoster: null, avatarBackdrop: null };
    render();
    expect(q("voice-avatar-fallback")!.className).toContain("opacity-100");
    expect(q("voice-avatar-poster")).toBeNull();
    expect(q("voice-avatar-frame")!.className).not.toContain("avatar-tile-fade");
    expect(q("voice-avatar-frame")!.className).toContain("shadow-raised");

    // Reduced motion: no video, but the still poster keeps the frame; without a poster there is no stage, as before.
    snap.value = { ...base, avatarState: "live", avatarPosterState: "ready", avatarPoster: "blob:p1", avatarBackdrop: "rgb(0, 160, 170)" };
    act(() => setReducedMotion(true));
    render();
    expect(q("voice-avatar-stage")).not.toBeNull();
    expect(q("voice-avatar-poster")!.getAttribute("src")).toBe("blob:p1");
    snap.value = { ...base, avatarState: "live", avatarPosterState: "loading", avatarPoster: null, avatarBackdrop: null };
    render();
    expect(q("voice-avatar-stage")).toBeNull();
  });

  it("shrinks smoothly to compact size only when hostCompact (visible card/keyboard) or narrow data-kb is active, syncing scroll and keeping video running", async () => {
    const call = makeCall();
    const syncScroll = vi.fn();
    snap.value = { avatarNegotiated: true, avatarState: "live", avatarShowing: true, avatarEnabled: true };

    // Wide or narrow screen with no visible waiting card on screen (`compact: false`): stays full size even if a pending card exists in VoiceBar.
    act(() => {
      setNarrowScreen(true);
      root.render(
        <ChatStageContext.Provider value={{ host: stageHost, visible: true, compact: false, syncScroll }}>
          <VoiceAvatarStage call={call as never} phase="listening" statusText="Listening" />
        </ChatStageContext.Provider>,
      );
    });
    expect(stageHost.querySelector('[data-testid="voice-avatar-stage"]')?.getAttribute("data-avatar-compact")).toBe("false");
    expect(stageHost.querySelector('[data-testid="voice-avatar-frame"]')?.className).toContain("w-[min(304px,36dvh,72vw)]");

    // Narrow screen / compact host with an open waiting card: shrinks to compact square, video surface remains visible, and syncScroll fires!
    syncScroll.mockClear();
    act(() => {
      root.render(
        <ChatStageContext.Provider value={{ host: stageHost, visible: true, compact: true, syncScroll }}>
          <VoiceAvatarStage call={call as never} phase="listening" statusText="Listening" />
        </ChatStageContext.Provider>,
      );
    });
    expect(stageHost.querySelector('[data-testid="voice-avatar-stage"]')?.getAttribute("data-avatar-compact")).toBe("true");
    expect(stageHost.querySelector('[data-testid="voice-avatar-frame"]')?.className).toContain("w-[min(112px,22dvh)]");
    expect(call.setAvatarSurface).toHaveBeenLastCalledWith("main", true, expect.any(HTMLCanvasElement), window);
    expect(syncScroll).toHaveBeenCalled();

    // Card dismissed: restores to full size and syncScroll fires.
    syncScroll.mockClear();
    act(() => {
      root.render(
        <ChatStageContext.Provider value={{ host: stageHost, visible: true, compact: false, syncScroll }}>
          <VoiceAvatarStage call={call as never} phase="listening" statusText="Listening" />
        </ChatStageContext.Provider>,
      );
    });
    expect(stageHost.querySelector('[data-testid="voice-avatar-stage"]')?.getAttribute("data-avatar-compact")).toBe("false");
    expect(syncScroll).toHaveBeenCalled();

    // On narrow screen, opening the on-screen keyboard (`:root[data-kb]`) also shrinks without hiding video, then restores.
    await act(async () => {
      document.documentElement.setAttribute("data-kb", "");
      await Promise.resolve();
    });
    expect(stageHost.querySelector('[data-testid="voice-avatar-stage"]')?.getAttribute("data-avatar-compact")).toBe("true");
    expect(call.setAvatarSurface).toHaveBeenLastCalledWith("main", true, expect.any(HTMLCanvasElement), window);
    await act(async () => {
      document.documentElement.removeAttribute("data-kb");
      await Promise.resolve();
    });
    expect(stageHost.querySelector('[data-testid="voice-avatar-stage"]')?.getAttribute("data-avatar-compact")).toBe("false");
  });

  it("does not shrink the stage solely from pending VoiceBar cards when no waiting card is open in ChatStageContext", () => {
    const call = makeCall();
    snap.value = {
      phase: { kind: "live", state: "listening" },
      link: "live",
      captions: [],
      runs: [],
      askingID: "ix-1",
      notice: null,
      tools: [],
      muted: false,
      dismissed: [],
      resendable: [],
      mustTapToInterrupt: false,
      avatarNegotiated: true,
      avatarState: "live",
      avatarShowing: true,
      avatarEnabled: true,
    };
    act(() => {
      setNarrowScreen(true);
      root.render(
        <ChatStageContext.Provider value={{ host: stageHost, visible: true, compact: false }}>
          <VoiceBar
            call={call as never}
            session={undefined}
            cards={[{ id: "ix-1", kind: "question" } as never]}
            label="Persona"
            persona="Persona"
            onStopAgent={() => {}}
          />
        </ChatStageContext.Provider>,
      );
    });
    expect(stageHost.querySelector('[data-testid="voice-avatar-stage"]')?.getAttribute("data-avatar-compact")).toBe("false");
  });

  it("exposes a single Interrupt button across VoiceBar + stage and switches toggle glyph between video and videoOff", () => {
    const call = makeCall();
    snap.value = {
      phase: { kind: "live", state: "speaking" },
      link: "live",
      captions: [],
      runs: [],
      askingID: null,
      features: ["avatar"],
      notice: null,
      tools: [],
      muted: false,
      dismissed: [],
      resendable: [],
      mustTapToInterrupt: false,
      avatarNegotiated: true,
      avatarState: "live",
      avatarShowing: false,
      avatarEnabled: true,
    };
    const renderBar = () =>
      root.render(
        <ChatStageContext.Provider value={{ host: stageHost, visible: true }}>
          <VoiceBar call={call as never} session={undefined} cards={[]} label="Persona" persona="Persona" onStopAgent={() => {}} />
        </ChatStageContext.Provider>,
      );
    act(renderBar);

    // While speaking with stage orb fallback visible, strictly one "Interrupt the voice" button exists (in VoiceBar).
    const orbButtons = document.body.querySelectorAll('button[data-testid="voice-orb"]');
    expect(orbButtons).toHaveLength(1);
    expect(host.contains(orbButtons[0]!)).toBe(true);
    expect(stageHost.querySelector('button[data-testid="voice-orb"]')).toBeNull();
    expect(stageHost.querySelector('span[data-testid="voice-orb"]')).not.toBeNull();

    // Toggle button changes its SVG glyph (video vs videoOff) when switched off.
    const toggleOnMarkup = host.querySelector('[data-testid="voice-avatar-toggle"] svg')?.innerHTML;
    snap.value = { ...snap.value, avatarEnabled: false };
    act(renderBar);
    const toggleOffMarkup = host.querySelector('[data-testid="voice-avatar-toggle"] svg')?.innerHTML;
    expect(toggleOnMarkup).toBeTruthy();
    expect(toggleOffMarkup).toBeTruthy();
    expect(toggleOffMarkup).not.toBe(toggleOnMarkup);
  });

  it("persists the Show avatar choice in localStorage and ships en/zh-Hans/ja copy", () => {
    localStorage.removeItem(AVATAR_ENABLED_KEY);
    expect(readAvatarEnabled()).toBe(true);
    writeAvatarEnabled(false);
    expect(readAvatarEnabled()).toBe(false);
    writeAvatarEnabled(true);
    expect(readAvatarEnabled()).toBe(true);
    localStorage.removeItem(AVATAR_ENABLED_KEY);

    for (const key of ["avatar_toggle", "avatar_label", "avatar_collapse", "avatar_expand"] as const) {
      expect(enVoice[key]).toBeTruthy();
      expect(zhVoice[key]).toBeTruthy();
      expect(jaVoice[key]).toBeTruthy();
    }
    expect(enVoice.avatar_expand).toBe("Expand avatar");
    expect(zhVoice.avatar_toggle).toBe("显示数字人");
  });
});
