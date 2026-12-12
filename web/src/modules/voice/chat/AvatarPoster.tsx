// The avatar's poster in a call's square frame (docs/assistant/voice.md 5.13 "Poster") and the tile's soft lower edge,
// shared by the stage above the chat and the Picture-in-Picture window.
import { useCallback, useState } from "react";
import { t } from "../../../i18n";
import { cx } from "../../../ui/atoms";

/** The poster as an <img> fitted as the video is (aspect-fit, centred). It fades in once, when its first picture has
 *  painted (or at once when that picture was ready before it mounted); a later picture, a new portrait mid-call, takes
 *  its place without fading: the browser keeps the old one on screen until the new one, decoded beforehand, is in. A
 *  picture that does not load is reported (`onBroken`), and the call shows its own avatar instead. */
export function AvatarPoster({ url, hidden, testID, onBroken }: {
  url: string;
  hidden: boolean;
  testID: string;
  onBroken?: (url: string) => void;
}) {
  const [shown, setShown] = useState(false);
  const painted = useCallback((el: HTMLImageElement | null) => {
    if (el && el.complete && el.naturalWidth > 0) setShown(true);
  }, []);
  return (
    <img
      ref={painted}
      data-testid={testID}
      src={url}
      alt={t("voice.avatar_label")}
      aria-hidden={hidden || undefined}
      draggable={false}
      decoding="async"
      onLoad={() => setShown(true)}
      onError={() => onBroken?.(url)}
      className={cx(
        "pointer-events-none absolute inset-0 size-full object-contain select-none transition-opacity duration-200 ease-out motion-reduce:transition-none",
        shown ? "opacity-100" : "opacity-0",
      )}
    />
  );
}

/** The tile's class while it shows a picture (the poster's or the video's): its lower part dissolves into the page on an
 *  eased curve (styles.css `.avatar-tile-fade`), so whatever the portrait ends in meets the page softly in either theme;
 *  the picture itself is not recoloured. The orb's tile keeps its lift instead. */
export const AVATAR_TILE_FADE = "avatar-tile-fade";
