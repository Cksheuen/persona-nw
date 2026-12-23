// The main chat's eva switch, before the composer's model pill (lib/eva-mode.ts): a bare toolbar pill like the model
// pill (no frame at rest, the capsule on hover), "eva" with a dot that is filled while on. It shows the hub's value; a
// click shows the change at once and goes back with a toast if the hub says no. A hub without the setting (an older one)
// gets no switch.
import { memo, useState } from "react";
import { t } from "../../i18n";
import { evaModeOf, saveEvaMode } from "../../lib/eva-mode";
import { useStore } from "../../lib/store";
import { cx, toast } from "../../ui/atoms";

export const EvaSwitch = memo(function EvaSwitch() {
  const mode = useStore((s) => evaModeOf(s.assistant));
  const [busy, setBusy] = useState(false);
  if (!mode) return null;
  const on = mode === "on";
  const title = t(on ? "chat-modelpill.eva_on_title" : "chat-modelpill.eva_off_title");
  const flip = async () => {
    setBusy(true);
    try {
      await saveEvaMode(!on);
    } catch (e) {
      toast(t("chat-modelpill.eva_failed", { reason: e instanceof Error ? e.message : String(e) }), "error");
    } finally {
      setBusy(false);
    }
  };
  return (
    <button
      type="button"
      role="switch"
      aria-checked={on}
      aria-label={t("chat-modelpill.eva_label")}
      title={title}
      data-eva-switch={mode}
      disabled={busy}
      // the caret stays in the message box (Tab still focuses the switch)
      onMouseDown={(e) => e.preventDefault()}
      onClick={() => void flip()}
      className={cx(
        "touch-hit flex h-[30px] shrink-0 items-center gap-1.5 rounded-full border border-transparent px-2.5 text-[13px] leading-normal whitespace-nowrap transition-colors duration-150",
        "hover:border-line-strong hover:bg-hover focus-visible:rounded-full! @max-[520px]/composer:text-[12px]",
        on ? "text-ink" : "text-ink-3",
        busy && "pointer-events-none opacity-50",
      )}
    >
      <span aria-hidden className={cx("size-[7px] shrink-0 rounded-full border transition-colors duration-150", on ? "border-accent bg-accent" : "border-ink-3 bg-transparent")} />
      <span>eva</span>
    </button>
  );
});
