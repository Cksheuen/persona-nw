// "eva · N" under a reply whose message carried eva's background memory (Segment.eva, from Item.eva): small and quiet,
// its tooltip says how many memory lines went in and about how many tokens.
import { t } from "../../i18n";
import type { EvaUse } from "../../lib/types";

export function EvaMark({ eva }: { eva: EvaUse }) {
  const title = t("chat-modelpill.eva_mark_title", { count: eva.items, tokens: eva.tokens });
  return (
    <span data-eva-mark={eva.items} title={title} aria-label={title} className="-mt-2 self-start text-[11px] leading-none text-ink-3 select-none">
      {t("chat-modelpill.eva_mark", { count: eva.items })}
    </span>
  );
}
