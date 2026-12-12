// Pure projection for `core/message.selection-toolbar` (#28869 Phase 3-a2).
// Aligns strictly with server/internal/assistant/uiplacements/uiplacementshttp/recommendation.go.
// Falls back to bundled defaults when no snapshot is available or the region has not been adopted yet.
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import { uIPlacementRegionID, type UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const SELECTION_TOOLBAR_REGION = uIPlacementRegionID("core/message.selection-toolbar" satisfies WebUIPlacementRegionID);

export const SELECTION_TOOLBAR_ENTRY_IDS = [
  "core/message.selection-copy",
  "core/message.selection-share",
  "core/message.selection-translate",
  "core/message.selection-ask-on-side",
  "core/message.selection-add-image",
] as const satisfies readonly WebUIPlacementEntryID[];

export type SelectionToolbarEntryID = (typeof SELECTION_TOOLBAR_ENTRY_IDS)[number];

export const SELECTION_TOOLBAR_DEFAULTS: Readonly<Record<SelectionToolbarEntryID, UIPlacementVisibility>> = {
  "core/message.selection-copy": "pinned",
  "core/message.selection-share": "pinned",
  "core/message.selection-translate": "pinned",
  "core/message.selection-ask-on-side": "pinned",
  "core/message.selection-add-image": "pinned",
};

export const selectionToolbarPlacementBinding = {
  region: "core/message.selection-toolbar" satisfies WebUIPlacementRegionID,
  entries: SELECTION_TOOLBAR_DEFAULTS,
} as const;

export interface ResolvedSelectionToolbarPlacements {
  /** True when `core/message.selection-toolbar` has live adopted Web placements. */
  live: boolean;
  visibility: Readonly<Record<SelectionToolbarEntryID, UIPlacementVisibility>>;
  order: readonly SelectionToolbarEntryID[];
  /** Visible entries in projected order (honoring explicit bucket.limit when set). */
  visible: readonly SelectionToolbarEntryID[];
}

const KNOWN_IDS = new Set<string>(SELECTION_TOOLBAR_ENTRY_IDS);

const BUNDLED_FALLBACK: ResolvedSelectionToolbarPlacements = {
  live: false,
  visibility: SELECTION_TOOLBAR_DEFAULTS,
  order: SELECTION_TOOLBAR_ENTRY_IDS,
  visible: SELECTION_TOOLBAR_ENTRY_IDS,
};

/** Resolve `core/message.selection-toolbar` for the active Web form factor (`web:regular` / `web:compact`). */
export function resolveSelectionToolbarPlacements(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ResolvedSelectionToolbarPlacements {
  if (!placements) return BUNDLED_FALLBACK;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === SELECTION_TOOLBAR_REGION);
  if (!bucket?.entries?.length) return BUNDLED_FALLBACK;

  const liveById = new Map<SelectionToolbarEntryID, UIPlacementVisibility>();
  const liveOrder: SelectionToolbarEntryID[] = [];
  for (const entry of bucket.entries) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility) continue;
    if (!KNOWN_IDS.has(entry.id)) continue;
    const id = entry.id as SelectionToolbarEntryID;
    if (!liveById.has(id)) liveOrder.push(id);
    liveById.set(id, entry.visibility);
  }
  if (!liveOrder.length) return BUNDLED_FALLBACK;

  const order: SelectionToolbarEntryID[] = [];
  const emitted = new Set<SelectionToolbarEntryID>();
  let cursor = 0;
  for (const id of SELECTION_TOOLBAR_ENTRY_IDS) {
    if (liveById.has(id)) {
      while (cursor < liveOrder.length) {
        const nextId = liveOrder[cursor++]!;
        if (emitted.has(nextId)) continue;
        order.push(nextId);
        emitted.add(nextId);
        break;
      }
    } else if (!emitted.has(id)) {
      order.push(id);
      emitted.add(id);
    }
  }
  for (const id of SELECTION_TOOLBAR_ENTRY_IDS) {
    if (!emitted.has(id)) {
      order.push(id);
      emitted.add(id);
    }
  }

  const visibility = { ...SELECTION_TOOLBAR_DEFAULTS };
  for (const [id, vis] of liveById) visibility[id] = vis;

  const limit = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  const allVisible = order.filter((id) => visibility[id] !== "hidden");
  const visible = limit === undefined ? allVisible : allVisible.slice(0, limit);

  return {
    live: true,
    visibility,
    order,
    visible,
  };
}
