// The small call window (#20700, docs/web/web.md "Voice chat"): who, what the voice does and for how long, Mute and End,
// drawn by React into the Document Picture-in-Picture window's own document (../outside.ts opens it, copies the page's
// styles into it, tries to resize when avatar mode changes, and closes it when the call ends). Adapts smoothly to the
// window's actual height so neither toggling the avatar on in a short 340x96 strip nor toggling it off in a tall
// 296x356 window leaves a squished square or a lone floating row.
import { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { t } from "../../../i18n";
import { cx, useNow } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import { barStatus } from "../bar-line";
import { useVoiceSnapshot } from "../calls";
import { liveClock } from "../live-clock";
import type { Outside } from "../outside";
import { AVATAR_TILE_FADE, AvatarPoster } from "./AvatarPoster";
import { avatarFallbackBackdrop, VoiceOrb } from "./VoiceBar";

/** Minimum PiP window height (CSS px) to stack a large square or tall audio card above the control strip. */
export const PIP_TALL_MIN_HEIGHT = 160;

/** Draws the call into window `w`; the returned function takes it out (the window closing). */
export function mountPipCall(w: Window, o: Outside): () => void {
  const root = createRoot(w.document.body);
  root.render(<PipCall o={o} win={w} />);
  return () => root.unmount();
}

export function PipCall({ o, win }: { o: Outside; win?: Window }) {
  const snap = useVoiceSnapshot(o.call);
  const now = useNow(1000, true);
  const [canvasEl, setCanvasEl] = useState<HTMLCanvasElement | null>(null);
  const targetWin = win ?? (typeof window !== "undefined" ? window : null);

  const [reducedMotion, setReducedMotion] = useState(() =>
    typeof matchMedia === "function" ? matchMedia("(prefers-reduced-motion: reduce)").matches : false,
  );
  const [docVisible, setDocVisible] = useState(() =>
    targetWin?.document ? targetWin.document.visibilityState === "visible" : true,
  );
  const [winHeight, setWinHeight] = useState(() =>
    targetWin && typeof targetWin.innerHeight === "number" ? targetWin.innerHeight : 0,
  );

  useEffect(() => {
    if (typeof matchMedia !== "function") return;
    const mq = matchMedia("(prefers-reduced-motion: reduce)");
    const onChange = () => {
      setReducedMotion(mq.matches);
      o.call.refreshAvatarVisibility?.();
    };
    setReducedMotion(mq.matches);
    mq.addEventListener?.("change", onChange);
    return () => mq.removeEventListener?.("change", onChange);
  }, [o.call]);

  useEffect(() => {
    const doc = targetWin?.document;
    if (!doc) return;
    const onChange = () => setDocVisible(doc.visibilityState === "visible");
    onChange();
    doc.addEventListener("visibilitychange", onChange);
    return () => doc.removeEventListener("visibilitychange", onChange);
  }, [targetWin]);

  useEffect(() => {
    if (!targetWin) return;
    const onResize = () => setWinHeight(targetWin.innerHeight || 0);
    onResize();
    targetWin.addEventListener?.("resize", onResize);
    return () => targetWin.removeEventListener?.("resize", onResize);
  }, [targetWin]);

  // Keep the avatar frame mounted (showing the poster, or the orb, when avatarState goes "off") while negotiated and
  // enabled; under reduced motion only with a poster, which it shows still (docs/assistant/voice.md 5.13 "Poster").
  const posterState = snap?.avatarPosterState ?? "none";
  const posterURL = posterState === "ready" ? (snap?.avatarPoster ?? null) : null;
  const avatarActive = Boolean(snap && snap.avatarNegotiated && snap.avatarEnabled && (!reducedMotion || posterURL));
  const pipVisible = avatarActive && docVisible;

  useEffect(() => {
    o.call.setAvatarSurface?.("pip", pipVisible, pipVisible ? canvasEl : null, pipVisible ? targetWin : null);
  }, [o.call, pipVisible, canvasEl, targetWin]);

  useEffect(() => () => {
    o.call.setAvatarSurface?.("pip", false, null, null);
  }, [o.call]);

  if (!snap) return null;
  const status = barStatus({ phase: snap.phase, link: snap.link, muted: snap.muted, working: false, tool: snap.tools.at(-1)?.label });
  const showing = Boolean(snap.avatarShowing);
  const tall = winHeight >= PIP_TALL_MIN_HEIGHT;
  const dim = status.orb === "muted" || status.orb === "paused" || status.orb === "ended";
  // The orb is the call's own avatar: only without a poster (none, or one that did not load).
  const orbShown = !showing && (posterState === "none" || posterState === "failed");
  const backdrop = orbShown ? undefined : (snap.avatarBackdrop ?? undefined);
  const frameStyle = backdrop ? { backgroundColor: backdrop } : undefined;

  const muteBtn = (
    <button
      type="button"
      data-testid="voice-pip-mute"
      aria-pressed={snap.muted}
      aria-label={snap.muted ? t("voice.unmute") : t("voice.mute")}
      title={snap.muted ? t("voice.unmute") : t("voice.mute")}
      onClick={() => o.call.setMuted(!snap.muted)}
      className={snap.muted ? "flex size-9 shrink-0 items-center justify-center rounded-full bg-accent-tint text-accent-ink" : "flex size-9 shrink-0 items-center justify-center rounded-full text-ink-2 shadow-hairline hover:bg-hover hover:text-ink"}
    >
      <Icon name={snap.muted ? "micOff" : "mic"} size={17} stroke={2} />
    </button>
  );

  const endBtn = (
    <button
      type="button"
      data-testid="voice-pip-end"
      aria-label={t("voice.end")}
      title={t("voice.end_hint")}
      onClick={o.end}
      className="flex size-9 shrink-0 items-center justify-center rounded-full bg-danger-fill text-white hover:brightness-105"
    >
      <Icon name="hangUp" size={17} stroke={1.9} />
    </button>
  );

  if (!avatarActive) {
    if (tall) {
      return (
        <div
          data-testid="voice-pip"
          data-pip-layout="tall-audio"
          className="flex h-screen flex-col bg-page text-ink"
        >
          <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2.5 px-4 py-3 text-center">
            <div className="flex size-20 items-center justify-center rounded-full bg-surface shadow-hairline">
              <VoiceOrb call={o.call} phase={status.orb} onInterrupt={() => o.call.interruptSpeech()} />
            </div>
            <div className="max-w-full truncate text-card-title font-semibold">{o.label}</div>
            <div className="max-w-full truncate text-label text-ink-2 tabular-nums">{`${status.text} · ${liveClock(now - o.since)}`}</div>
          </div>
          <div className="flex shrink-0 items-center justify-center gap-3 border-t border-line bg-surface px-3 py-2.5">
            {muteBtn}
            {endBtn}
          </div>
        </div>
      );
    }
    return (
      <div
        data-testid="voice-pip"
        data-pip-layout="strip"
        className="flex h-screen items-center gap-2.5 bg-page px-3 text-ink"
      >
        <VoiceOrb call={o.call} phase={status.orb} onInterrupt={() => o.call.interruptSpeech()} />
        <div className="min-w-0 flex-1">
          <div className="truncate text-meta font-semibold">{o.label}</div>
          <div className="truncate text-label text-ink-2 tabular-nums">{`${status.text} · ${liveClock(now - o.since)}`}</div>
        </div>
        {muteBtn}
        {endBtn}
      </div>
    );
  }

  if (!tall) {
    return (
      <div
        data-testid="voice-pip"
        data-pip-avatar="true"
        data-pip-layout="avatar-strip"
        data-avatar-showing={showing ? "true" : "false"}
        className="flex h-screen items-center gap-2.5 bg-page px-2.5 text-ink"
      >
        <div
          className={cx("relative aspect-square h-[min(72px,calc(100vh-16px))] shrink-0 overflow-clip rounded-stage", orbShown ? "shadow-hairline" : AVATAR_TILE_FADE, !backdrop && "bg-inset")}
          style={frameStyle}
        >
          <div
            data-testid="voice-pip-avatar-fallback"
            aria-hidden={!orbShown || undefined}
            className={cx(
              "absolute inset-0 flex items-center justify-center transition-opacity duration-200 ease-out motion-reduce:transition-none",
              orbShown ? "opacity-100" : "pointer-events-none opacity-0",
            )}
            style={{ background: avatarFallbackBackdrop(dim) }}
          >
            <div className="w-[68%]">
              <VoiceOrb call={o.call} phase={status.orb} variant="stage" onInterrupt={() => o.call.interruptSpeech()} decorative={!orbShown} />
            </div>
          </div>
          {posterURL && <AvatarPoster url={posterURL} hidden={showing} testID="voice-pip-avatar-poster" onBroken={(u) => o.call.avatarPosterBroken?.(u)} />}
          <canvas
            ref={setCanvasEl}
            role="img"
            data-testid="voice-pip-avatar-canvas"
            aria-label={t("voice.avatar_label")}
            aria-hidden={!showing || undefined}
            className={cx(
              "absolute inset-0 size-full transition-opacity duration-200 ease-out motion-reduce:transition-none",
              showing ? "opacity-100" : "pointer-events-none opacity-0",
            )}
          />
        </div>
        <div className="min-w-0 flex-1">
          <div className="truncate text-meta font-semibold">{o.label}</div>
          <div className="truncate text-label text-ink-2 tabular-nums">{`${status.text} · ${liveClock(now - o.since)}`}</div>
        </div>
        {muteBtn}
        {endBtn}
      </div>
    );
  }

  return (
    <div
      data-testid="voice-pip"
      data-pip-avatar="true"
      data-pip-layout="stacked"
      data-avatar-showing={showing ? "true" : "false"}
      className="flex h-screen flex-col bg-page text-ink"
    >
      <div className="flex min-h-0 flex-1 p-2.5 pb-2">
        <div className="flex size-full items-center justify-center [container-type:size]">
          <div
            className={cx("relative aspect-square w-[min(100cqw,100cqh)] shrink-0 overflow-clip rounded-stage", orbShown ? "shadow-card" : AVATAR_TILE_FADE, !backdrop && "bg-inset")}
            style={frameStyle}
          >
            <div
              data-testid="voice-pip-avatar-fallback"
              aria-hidden={!orbShown || undefined}
              className={cx(
                "absolute inset-0 flex items-center justify-center transition-opacity duration-200 ease-out motion-reduce:transition-none",
                orbShown ? "opacity-100" : "pointer-events-none opacity-0",
              )}
              style={{ background: avatarFallbackBackdrop(dim) }}
            >
              <div className="w-[56%] max-w-[144px]">
                <VoiceOrb call={o.call} phase={status.orb} variant="stage" onInterrupt={() => o.call.interruptSpeech()} decorative={!orbShown} />
              </div>
            </div>
            {posterURL && <AvatarPoster url={posterURL} hidden={showing} testID="voice-pip-avatar-poster" onBroken={(u) => o.call.avatarPosterBroken?.(u)} />}
            <canvas
              ref={setCanvasEl}
              role="img"
              data-testid="voice-pip-avatar-canvas"
              aria-label={t("voice.avatar_label")}
              aria-hidden={!showing || undefined}
              className={cx(
                "absolute inset-0 size-full transition-opacity duration-200 ease-out motion-reduce:transition-none",
                showing ? "opacity-100" : "pointer-events-none opacity-0",
              )}
            />
            </div>
        </div>
      </div>
      <div className="flex shrink-0 items-center gap-2 border-t border-line bg-surface px-3 py-2">
        <div className="min-w-0 flex-1">
          <div className="truncate text-meta font-semibold">{o.label}</div>
          <div className="truncate text-label text-ink-2 tabular-nums">{`${status.text} · ${liveClock(now - o.since)}`}</div>
        </div>
        {muteBtn}
        {endBtn}
      </div>
    </div>
  );
}
