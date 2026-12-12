// Collapsible large square live talking-head avatar stage above the chat transcript (docs/assistant/voice.md 5.13).
// Renders a 1:1 rounded tile on the page itself (no band or rule behind it, no outline) whose lower part dissolves into
// the page on an eased curve, so the picture's lower edge blends into the page whatever the portrait ends in, in either
// theme; the picture itself is never recoloured. Inside, the decoded H.264 canvas cross-fades in place over
// the avatar's poster (5.13 "Poster"), or, without one, over the decorative VoiceOrb: transitions (including avatar
// state `off`) never jump the layout without user action. With a poster known the orb never shows: the tile's plain
// backdrop while the picture loads, then the poster. On narrow screens while a waiting card or on-screen keyboard needs
// vertical space, smoothly shrinks to a compact square without hiding or stopping video.
// Closes `/avatar/ws` and sends `avatar_view{on:false}` whenever collapsed, page-hidden, tab-switched, or with reduced
// motion; under reduced motion the stage shows only the still poster, and without one it is not shown.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useChatStageHost } from "../../../core/ChatSlots";
import { t } from "../../../i18n";
import { NARROW, useMedia } from "../../../lib/viewport";
import { cx } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import type { OrbPhase } from "../bar-line";
import { useVoiceSnapshot } from "../calls";
import type { VoiceConversation } from "../conversation";
import { AVATAR_TILE_FADE, AvatarPoster } from "./AvatarPoster";
import { avatarFallbackBackdrop, VoiceOrb } from "./VoiceBar";

function useReducedMotion(call: VoiceConversation): boolean {
  const [reduced, setReduced] = useState(() =>
    typeof matchMedia === "function" ? matchMedia("(prefers-reduced-motion: reduce)").matches : false,
  );
  useEffect(() => {
    if (typeof matchMedia !== "function") return;
    const mq = matchMedia("(prefers-reduced-motion: reduce)");
    const onChange = () => {
      setReduced(mq.matches);
      call.refreshAvatarVisibility();
    };
    setReduced(mq.matches);
    mq.addEventListener?.("change", onChange);
    return () => mq.removeEventListener?.("change", onChange);
  }, [call]);
  return reduced;
}

function usePageVisible(): boolean {
  const [visible, setVisible] = useState(() =>
    typeof document === "undefined" ? true : document.visibilityState === "visible",
  );
  useEffect(() => {
    if (typeof document === "undefined") return;
    const onChange = () => setVisible(document.visibilityState === "visible");
    onChange();
    document.addEventListener("visibilitychange", onChange);
    return () => document.removeEventListener("visibilitychange", onChange);
  }, []);
  return visible;
}

/** Tracks `:root[data-kb]` written by `useKeyboardFrame` (lib/viewport.ts) while an on-screen keyboard is open. */
function useDocumentKeyboard(): boolean {
  const [open, setOpen] = useState(() =>
    typeof document !== "undefined" && document.documentElement.hasAttribute("data-kb"),
  );
  useEffect(() => {
    if (typeof document === "undefined" || typeof MutationObserver === "undefined") return;
    const root = document.documentElement;
    const sync = () => setOpen(root.hasAttribute("data-kb"));
    sync();
    const obs = new MutationObserver(sync);
    obs.observe(root, { attributes: true, attributeFilter: ["data-kb"] });
    return () => obs.disconnect();
  }, []);
  return open;
}

export function VoiceAvatarStage({ call, phase, statusText }: {
  call: VoiceConversation;
  phase: OrbPhase;
  statusText: string;
}) {
  const snap = useVoiceSnapshot(call);
  const { host, visible: chatVisible, compact: hostCompact, syncScroll } = useChatStageHost();
  const pageVisible = usePageVisible();
  const reducedMotion = useReducedMotion(call);
  const narrow = useMedia(NARROW);
  const kbOpen = useDocumentKeyboard();
  const [collapsed, setCollapsed] = useState(false);
  const [canvasEl, setCanvasEl] = useState<HTMLCanvasElement | null>(null);
  const wrapRef = useRef<HTMLDivElement | null>(null);
  const frameRef = useRef<HTMLDivElement | null>(null);
  const lastGeomRef = useRef<{ w: number; pad: number } | null>(null);
  const animRafRef = useRef<number | null>(null);

  // Keep the stage mounted (with the poster or the orb inside when not live) while negotiated and enabled, including
  // when avatarState goes "off" (lost, no_video, paused on hold/wake) so the transcript never jumps unprompted. Under
  // reduced motion there is no video: the stage shows the still poster, and without one it is not shown (as before).
  const posterState = snap?.avatarPosterState ?? "none";
  const posterURL = posterState === "ready" ? (snap?.avatarPoster ?? null) : null;
  const stageMounted = Boolean(snap && snap.avatarNegotiated && snap.avatarEnabled && (!reducedMotion || posterURL));
  const stageVisible = stageMounted && !collapsed && chatVisible && pageVisible;
  const compact = Boolean(hostCompact) || (narrow && kbOpen);

  useEffect(() => {
    const win = typeof window !== "undefined" ? window : null;
    call.setAvatarSurface("main", stageVisible, stageVisible ? canvasEl : null, stageVisible ? win : null);
  }, [call, stageVisible, canvasEl]);

  useEffect(() => () => {
    call.setAvatarSurface("main", false, null, null);
  }, [call]);

  // Keep baseline stage geometry fresh across viewport resizes when no compact transition is running.
  useEffect(() => {
    if (!stageMounted || collapsed || typeof ResizeObserver === "undefined") return;
    const frame = frameRef.current;
    const wrap = wrapRef.current;
    if (!frame || !wrap) return;
    const ro = new ResizeObserver(() => {
      if (animRafRef.current !== null) return;
      const w = frame.getBoundingClientRect().width;
      const pad = parseFloat(getComputedStyle(wrap).paddingTop) || 0;
      if (w > 0) lastGeomRef.current = { w, pad };
    });
    ro.observe(frame);
    return () => ro.disconnect();
  }, [stageMounted, collapsed]);

  // Drive compact <-> full size transitions in rAF and synchronously sync the chat scroller every frame so a
  // bottom-pinned transcript never dips while the stage restores to full size.
  useLayoutEffect(() => {
    if (animRafRef.current !== null) {
      cancelAnimationFrame(animRafRef.current);
      animRafRef.current = null;
    }
    const frame = frameRef.current;
    const wrap = wrapRef.current;
    if (!stageMounted || collapsed || !frame || !wrap) {
      lastGeomRef.current = null;
      return;
    }
    frame.style.width = "";
    wrap.style.paddingTop = "";
    wrap.style.paddingBottom = "";
    const toW = frame.getBoundingClientRect().width;
    const toPad = parseFloat(getComputedStyle(wrap).paddingTop) || 0;
    const prev = lastGeomRef.current;
    if (!prev || prev.w <= 0 || toW <= 0 || reducedMotion || Math.abs(toW - prev.w) < 1 || typeof requestAnimationFrame !== "function") {
      lastGeomRef.current = toW > 0 ? { w: toW, pad: toPad } : null;
      syncScroll?.();
      return;
    }
    const fromW = prev.w;
    const fromPad = prev.pad;
    frame.style.width = `${fromW}px`;
    wrap.style.paddingTop = `${fromPad}px`;
    wrap.style.paddingBottom = `${fromPad}px`;
    syncScroll?.();
    const start = performance.now();
    const duration = 200;
    const step = (now: number) => {
      const p = Math.min(1, Math.max(0, (now - start) / duration));
      const eased = 1 - Math.pow(1 - p, 3);
      if (p < 1) {
        const w = fromW + (toW - fromW) * eased;
        const pad = fromPad + (toPad - fromPad) * eased;
        frame.style.width = `${w}px`;
        wrap.style.paddingTop = `${pad}px`;
        wrap.style.paddingBottom = `${pad}px`;
        lastGeomRef.current = { w, pad };
        syncScroll?.();
        animRafRef.current = requestAnimationFrame(step);
      } else {
        animRafRef.current = null;
        frame.style.width = "";
        wrap.style.paddingTop = "";
        wrap.style.paddingBottom = "";
        lastGeomRef.current = { w: toW, pad: toPad };
        syncScroll?.();
      }
    };
    animRafRef.current = requestAnimationFrame(step);
    return () => {
      if (animRafRef.current !== null) {
        cancelAnimationFrame(animRafRef.current);
        animRafRef.current = null;
      }
    };
  }, [compact, stageMounted, collapsed, reducedMotion, syncScroll]);

  if (!snap || !stageMounted) return null;

  const showing = snap.avatarShowing;
  const dim = phase === "muted" || phase === "paused" || phase === "ended";
  // The orb is the call's own avatar: only without a poster (none, or one that did not load).
  const orbShown = !showing && (posterState === "none" || posterState === "failed");
  // Behind a picture fitted aspect-fit: its own edge colour, so a picture that is not square shows no bars.
  const backdrop = orbShown ? null : (snap.avatarBackdrop ?? null);

  const content = collapsed ? (
    <div
      data-testid="voice-avatar-collapsed"
      className="relative z-10 border-b border-line bg-surface"
    >
      <div className="mx-auto flex w-full max-w-[880px] items-center justify-between gap-2 px-4 py-1.5 sm:px-7">
        <div className="flex min-w-0 items-center gap-2">
          <Icon
            name={snap.avatarState === "off" ? "videoOff" : "video"}
            size={14}
            stroke={2}
            className={snap.avatarState === "live" ? "shrink-0 text-ai" : "shrink-0 text-ink-3"}
          />
          <span className="truncate text-label font-medium text-ink">{t("voice.avatar_label")}</span>
          <span className="truncate text-label text-ink-3">{statusText}</span>
        </div>
        <button
          type="button"
          data-testid="voice-avatar-expand"
          aria-expanded={false}
          aria-label={t("voice.avatar_expand")}
          onClick={() => setCollapsed(false)}
          className="touch-hit flex shrink-0 items-center gap-1 rounded-control px-2 py-1 text-label font-medium whitespace-nowrap text-ink-2 transition-colors hover:bg-hover hover:text-ink"
        >
          <span>{t("voice.avatar_expand")}</span>
          <Icon name="chevron" size={13} stroke={2} />
        </button>
      </div>
      <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 top-full h-6 bg-gradient-to-b from-page via-page/80 to-transparent" />
    </div>
  ) : (
    <div
      data-testid="voice-avatar-stage"
      data-avatar-showing={showing ? "true" : "false"}
      data-avatar-state={snap.avatarState}
      data-avatar-compact={compact ? "true" : "false"}
      data-avatar-poster={posterState}
      className="relative z-10 bg-page"
    >
      <div
        ref={wrapRef}
        className={cx(
          "mx-auto flex w-full max-w-[880px] items-center justify-center px-4 sm:px-7",
          compact ? "py-2" : "py-3 sm:py-4",
        )}
      >
        <div className="relative flex items-start">
          <div
            ref={frameRef}
            data-testid="voice-avatar-frame"
            className={cx(
              "relative aspect-square shrink-0 overflow-clip rounded-stage transition-shadow duration-200 ease-out motion-reduce:transition-none",
              compact ? "w-[min(112px,22dvh)]" : "w-[min(304px,36dvh,72vw)]",
              backdrop ? null : "bg-inset",
              // A picture's tile dissolves into the page at its bottom; the orb's tile keeps its lift.
              orbShown ? "shadow-raised" : AVATAR_TILE_FADE,
            )}
            style={backdrop ? { backgroundColor: backdrop } : undefined}
          >
            {/* Fallback orb layer occupies the exact same square footprint so switching never jumps the layout. */}
            <div
              data-testid="voice-avatar-fallback"
              aria-hidden={!orbShown || undefined}
              className={cx(
                "absolute inset-0 flex items-center justify-center transition-opacity duration-200 ease-out motion-reduce:transition-none",
                orbShown ? "opacity-100" : "pointer-events-none opacity-0",
              )}
              style={{ background: avatarFallbackBackdrop(dim) }}
            >
              <div className="w-[56%] max-w-[168px]">
                <VoiceOrb call={call} phase={phase} variant="stage" decorative />
              </div>
            </div>
            {/* The avatar's poster, fitted as the video is: the video fades in over it and out to it, nothing moving. */}
            {posterURL && (
              <AvatarPoster url={posterURL} hidden={showing} testID="voice-avatar-poster" onBroken={(u) => call.avatarPosterBroken?.(u)} />
            )}
            {/* Live 512x512 H.264 canvas drawn aspect-fit; fades cleanly over the orb once frames arrive. */}
            <canvas
              ref={setCanvasEl}
              role="img"
              data-testid="voice-avatar-canvas"
              aria-label={t("voice.avatar_label")}
              aria-hidden={!showing || undefined}
              className={cx(
                "absolute inset-0 size-full transition-opacity duration-200 ease-out motion-reduce:transition-none",
                showing ? "opacity-100" : "pointer-events-none opacity-0",
              )}
            />
          </div>
          <button
            type="button"
            data-testid="voice-avatar-collapse"
            aria-expanded={true}
            aria-label={t("voice.avatar_collapse")}
            title={t("voice.avatar_collapse")}
            onClick={() => setCollapsed(true)}
            className="touch-hit absolute top-0 left-full ml-2 flex size-8 items-center justify-center rounded-full bg-surface text-ink-2 shadow-btn transition-colors hover:bg-hover hover:text-ink sm:ml-2.5"
          >
            <Icon name="chevron" size={15} stroke={2} className="rotate-180" />
          </button>
        </div>
      </div>
      {/* Soft fade over the transcript's top padding so scrolled-up message bubbles never peek out as a hard bar. */}
      <div aria-hidden="true" className="pointer-events-none absolute inset-x-0 top-full h-6 bg-gradient-to-b from-page via-page/80 to-transparent" />
    </div>
  );

  return host ? createPortal(content, host) : content;
}
