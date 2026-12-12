// Pure runtime projection for `core/tasks.detail-toolbar` (#28869 Phase 5-3).
// Aligns strictly with server/internal/assistant/uiplacements/uiplacementshttp/recommendation.go.
// Governs lifecycle menu items (`done-check`, `quiet`, `refresh`, `delete`), `handoff`,
// `open-deliverables`, and `watch-info` under Option A per-client scopes (`web:regular` / `web:compact`).
import type { PublicPlacements } from "../../lib/ui-placements-client";
import { projectUIPlacements, webUIPlacementScope, type UIPlacementFormFactor } from "../../lib/ui-placements-projection";
import type { WebUIPlacementEntryID, WebUIPlacementRegionID } from "../../lib/ui-placements-registry";
import type { UIPlacementVisibility } from "../../lib/ui-placements-wire";

export const TASKS_DETAIL_TOOLBAR_REGION = "core/tasks.detail-toolbar" satisfies WebUIPlacementRegionID;

export const TASKS_DONE_CHECK = "core/tasks.done-check" satisfies WebUIPlacementEntryID;
export const TASKS_QUIET = "core/tasks.quiet" satisfies WebUIPlacementEntryID;
export const TASKS_REFRESH = "core/tasks.refresh" satisfies WebUIPlacementEntryID;
export const TASKS_DELETE = "core/tasks.delete" satisfies WebUIPlacementEntryID;
export const TASKS_OPEN_DELIVERABLES = "core/tasks.open-deliverables" satisfies WebUIPlacementEntryID;
export const TASKS_HANDOFF = "core/tasks.handoff" satisfies WebUIPlacementEntryID;
export const TASKS_WATCH_INFO = "core/tasks.watch-info" satisfies WebUIPlacementEntryID;

export const TASKS_DETAIL_TOOLBAR_ENTRY_IDS = [
  TASKS_DONE_CHECK,
  TASKS_QUIET,
  TASKS_REFRESH,
  TASKS_DELETE,
  TASKS_OPEN_DELIVERABLES,
  TASKS_HANDOFF,
  TASKS_WATCH_INFO,
] as const satisfies readonly WebUIPlacementEntryID[];

export type TasksDetailToolbarEntryID = (typeof TASKS_DETAIL_TOOLBAR_ENTRY_IDS)[number];

export type TasksDetailHeaderActionID =
  | typeof TASKS_DONE_CHECK
  | typeof TASKS_QUIET
  | typeof TASKS_REFRESH
  | typeof TASKS_DELETE
  | typeof TASKS_HANDOFF;

const HEADER_ACTION_IDS = new Set<string>([
  TASKS_DONE_CHECK,
  TASKS_QUIET,
  TASKS_REFRESH,
  TASKS_DELETE,
  TASKS_HANDOFF,
]);

export const tasksDetailToolbarPlacementBinding = {
  region: TASKS_DETAIL_TOOLBAR_REGION,
  entries: {
    [TASKS_DONE_CHECK]: { defaultVisibility: "more" as UIPlacementVisibility },
    [TASKS_QUIET]: { defaultVisibility: "more" as UIPlacementVisibility },
    [TASKS_REFRESH]: { defaultVisibility: "more" as UIPlacementVisibility },
    [TASKS_DELETE]: { defaultVisibility: "more" as UIPlacementVisibility },
    [TASKS_OPEN_DELIVERABLES]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [TASKS_HANDOFF]: { defaultVisibility: "pinned" as UIPlacementVisibility },
    [TASKS_WATCH_INFO]: { defaultVisibility: "pinned" as UIPlacementVisibility },
  },
} as const;

const KNOWN_IDS = new Set<string>(TASKS_DETAIL_TOOLBAR_ENTRY_IDS);

export interface ProjectedTasksDetailToolbar {
  /** Header actions rendered directly in the sticky detail bar, in projected order. */
  pinnedHeader: readonly TasksDetailHeaderActionID[];
  /** Header actions tucked inside the ⋯ overflow menu, in projected order. */
  moreHeader: readonly TasksDetailHeaderActionID[];
  /** Effective visibility for every registered entry in `core/tasks.detail-toolbar`. */
  visibility: Readonly<Record<TasksDetailToolbarEntryID, UIPlacementVisibility>>;
  /** Whether task deliverables sections (`TaskDeliverables`) are visible. */
  showDeliverables: boolean;
  /** Whether command watch controls (`TaskWatchInfo`) are visible. */
  showWatchInfo: boolean;
  limit?: number;
}

const BUNDLED_VISIBILITY: Readonly<Record<TasksDetailToolbarEntryID, UIPlacementVisibility>> = {
  [TASKS_DONE_CHECK]: "more",
  [TASKS_QUIET]: "more",
  [TASKS_REFRESH]: "more",
  [TASKS_DELETE]: "more",
  [TASKS_OPEN_DELIVERABLES]: "pinned",
  [TASKS_HANDOFF]: "pinned",
  [TASKS_WATCH_INFO]: "pinned",
};

const BUNDLED_FALLBACK: ProjectedTasksDetailToolbar = {
  pinnedHeader: [TASKS_HANDOFF],
  moreHeader: [TASKS_DONE_CHECK, TASKS_QUIET, TASKS_REFRESH, TASKS_DELETE],
  visibility: BUNDLED_VISIBILITY,
  showDeliverables: true,
  showWatchInfo: true,
};

export function projectTasksDetailToolbar(
  placements: PublicPlacements | undefined,
  formFactor: UIPlacementFormFactor,
): ProjectedTasksDetailToolbar {
  if (!placements) return BUNDLED_FALLBACK;
  const bucket = projectUIPlacements(
    placements.layout,
    placements.recommendation,
    webUIPlacementScope(formFactor),
  ).find((item) => item.region_id === TASKS_DETAIL_TOOLBAR_REGION);
  if (!bucket?.entries?.length) return BUNDLED_FALLBACK;

  const liveById = new Map<TasksDetailToolbarEntryID, UIPlacementVisibility>();
  const liveOrder: TasksDetailToolbarEntryID[] = [];
  for (const entry of bucket.entries) {
    if (!entry.binding?.hosts.includes("web") || !entry.visibility || !KNOWN_IDS.has(entry.id)) continue;
    const id = entry.id as TasksDetailToolbarEntryID;
    if (!liveById.has(id)) liveOrder.push(id);
    liveById.set(id, entry.visibility);
  }
  if (!liveOrder.length) return BUNDLED_FALLBACK;

  // Preserve projected order for adopted entries while keeping any unadopted entry in its canonical slot.
  const order: TasksDetailToolbarEntryID[] = [];
  const emitted = new Set<TasksDetailToolbarEntryID>();
  let cursor = 0;
  for (const id of TASKS_DETAIL_TOOLBAR_ENTRY_IDS) {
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
  for (const id of TASKS_DETAIL_TOOLBAR_ENTRY_IDS) {
    if (!emitted.has(id)) {
      order.push(id);
      emitted.add(id);
    }
  }

  const visibility = { ...BUNDLED_VISIBILITY };
  for (const [id, vis] of liveById) visibility[id] = vis;

  const cap = bucket.limit !== undefined && bucket.limit >= 0 ? bucket.limit : undefined;
  const pinnedHeader: TasksDetailHeaderActionID[] = [];
  const spilledHeader: TasksDetailHeaderActionID[] = [];
  const explicitMoreHeader: TasksDetailHeaderActionID[] = [];

  for (const id of order) {
    if (!HEADER_ACTION_IDS.has(id)) continue;
    const headerId = id as TasksDetailHeaderActionID;
    const vis = visibility[headerId];
    if (vis === "pinned") {
      if (cap === undefined || pinnedHeader.length < cap) {
        pinnedHeader.push(headerId);
      } else {
        visibility[headerId] = "more";
        spilledHeader.push(headerId);
      }
    } else if (vis === "more") {
      explicitMoreHeader.push(headerId);
    }
  }

  return {
    pinnedHeader,
    moreHeader: [...spilledHeader, ...explicitMoreHeader],
    visibility,
    showDeliverables: visibility[TASKS_OPEN_DELIVERABLES] !== "hidden",
    showWatchInfo: visibility[TASKS_WATCH_INFO] !== "hidden",
    limit: bucket.limit,
  };
}
