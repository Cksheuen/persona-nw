// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { PublicPlacements } from "../../lib/ui-placements-client";
import {
  uIPlacementID,
  uIPlacementManagerID,
  uIPlacementRegionID,
  uIPlacementRevision,
  uIPlacementScope,
  type UIPlacementBucket,
  type UIPlacementVisibility,
} from "../../lib/ui-placements-wire";

const placementsState = vi.hoisted(() => ({
  value: undefined as PublicPlacements | undefined,
  narrow: false,
}));

vi.hoisted(() => {
  globalThis.ResizeObserver ??= class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

vi.mock("../../lib/ui-placements-client", async (original) => ({
  ...(await original<typeof import("../../lib/ui-placements-client")>()),
  usePublicUIPlacements: () => placementsState.value,
}));

vi.mock("../../lib/viewport", async (original) => ({
  ...(await original<typeof import("../../lib/viewport")>()),
  useMedia: () => placementsState.narrow,
}));

vi.mock("../../features/tasks/lazy-task-dialog", () => ({
  HandoverDialog: Object.assign(() => null, { preload: () => Promise.resolve() }),
}));

import { clearTaskCache, taskID, taskManagerID, type TaskDetailsResponse } from "../../features/tasks";
import { initI18n, t } from "../../i18n";
import { settleRosterDefault } from "../../lib/manager-choice";
import { setRoster } from "../../lib/managers";
import TaskDeliverables from "../assistant/TaskDeliverables";
import { TaskWatchInfo } from "../assistant/TaskWatchInfo";
import { TaskDetailView } from "./TaskDetailView";
import { TasksBasicPage } from "./TasksBasicPage";
import {
  projectTasksBoardToolbar,
  TASKS_BOARD_FIND,
  TASKS_BOARD_TOOLBAR_REGION,
  TASKS_OPEN_DETAIL,
} from "./tasks-board-toolbar-placements";
import {
  projectTasksDetailToolbar,
  TASKS_DELETE,
  TASKS_DETAIL_TOOLBAR_REGION,
  TASKS_DONE_CHECK,
  TASKS_HANDOFF,
  TASKS_OPEN_DELIVERABLES,
  TASKS_QUIET,
  TASKS_REFRESH,
  TASKS_WATCH_INFO,
} from "./tasks-detail-toolbar-placements";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const owner = {
  kind: "hub_public" as const,
  hub_scope: "hub-1",
  manager_id: uIPlacementManagerID("default"),
};

const webEntry = (id: string, visibility: UIPlacementVisibility) => ({
  id: uIPlacementID(id),
  visibility,
  binding: { hosts: ["web"] },
});

const defaultBoardBucket: UIPlacementBucket = {
  scope: uIPlacementScope("global"),
  region_id: uIPlacementRegionID(TASKS_BOARD_TOOLBAR_REGION),
  entries: [
    webEntry(TASKS_BOARD_FIND, "pinned"),
    webEntry(TASKS_OPEN_DETAIL, "pinned"),
  ],
};

const defaultDetailBucket: UIPlacementBucket = {
  scope: uIPlacementScope("global"),
  region_id: uIPlacementRegionID(TASKS_DETAIL_TOOLBAR_REGION),
  entries: [
    webEntry(TASKS_DONE_CHECK, "more"),
    webEntry(TASKS_QUIET, "more"),
    webEntry(TASKS_REFRESH, "more"),
    webEntry(TASKS_DELETE, "more"),
    webEntry(TASKS_OPEN_DELIVERABLES, "pinned"),
    webEntry(TASKS_HANDOFF, "pinned"),
    webEntry(TASKS_WATCH_INFO, "pinned"),
  ],
};

function makeSnapshot(overrides: UIPlacementBucket[] = []): PublicPlacements {
  return {
    layout: {
      owner,
      revision: uIPlacementRevision("rev-1"),
      baseline: [defaultBoardBucket, defaultDetailBucket],
      overrides,
    },
    recommendation: {
      digest: "digest-1",
      baseline: [defaultBoardBucket, defaultDetailBucket],
    },
  };
}

const flush = async (times = 8) => {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

describe("Tasks board & detail toolbar projections", () => {
  it("projects core/tasks.board-toolbar defaults and scope overrides", () => {
    expect(projectTasksBoardToolbar(undefined, "regular")).toMatchObject({
      showBoardFind: true,
      showOpenDetail: true,
    });

    const snap = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TASKS_BOARD_TOOLBAR_REGION),
        entries: [{ id: uIPlacementID(TASKS_BOARD_FIND), visibility: "hidden" }],
      },
      {
        scope: uIPlacementScope("web:compact"),
        region_id: uIPlacementRegionID(TASKS_BOARD_TOOLBAR_REGION),
        entries: [{ id: uIPlacementID(TASKS_OPEN_DETAIL), visibility: "hidden" }],
      },
    ]);

    expect(projectTasksBoardToolbar(snap, "regular")).toMatchObject({
      showBoardFind: false,
      showOpenDetail: true,
    });
    expect(projectTasksBoardToolbar(snap, "compact")).toMatchObject({
      showBoardFind: true,
      showOpenDetail: false,
    });
  });

  it("projects core/tasks.detail-toolbar defaults, pins, hides, and reorders", () => {
    const bundled = projectTasksDetailToolbar(undefined, "regular");
    expect(bundled.pinnedHeader).toEqual([TASKS_HANDOFF]);
    expect(bundled.moreHeader).toEqual([TASKS_DONE_CHECK, TASKS_QUIET, TASKS_REFRESH, TASKS_DELETE]);
    expect(bundled.showDeliverables).toBe(true);
    expect(bundled.showWatchInfo).toBe(true);

    const snap = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TASKS_DETAIL_TOOLBAR_REGION),
        entries: [
          { id: uIPlacementID(TASKS_DONE_CHECK), visibility: "pinned" },
          { id: uIPlacementID(TASKS_REFRESH), visibility: "pinned" },
          { id: uIPlacementID(TASKS_HANDOFF), visibility: "more" },
          { id: uIPlacementID(TASKS_OPEN_DELIVERABLES), visibility: "hidden" },
          { id: uIPlacementID(TASKS_WATCH_INFO), visibility: "hidden" },
        ],
      },
    ]);

    const projected = projectTasksDetailToolbar(snap, "regular");
    expect(projected.pinnedHeader).toEqual([TASKS_DONE_CHECK, TASKS_REFRESH]);
    expect(projected.moreHeader).toEqual([TASKS_QUIET, TASKS_DELETE, TASKS_HANDOFF]);
    expect(projected.showDeliverables).toBe(false);
    expect(projected.showWatchInfo).toBe(false);
  });
});

describe("Tasks runtime placement wiring", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    await initI18n("en");
    clearTaskCache();
    settleRosterDefault();
    setRoster({ default: "assistant", managers: [{ id: "assistant", name: "Home", online: true, tasks_contracts_v1: true }] });
    placementsState.value = undefined;
    placementsState.narrow = false;
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(async () => {
    act(() => root.unmount());
    host.remove();
    document.body.innerHTML = "";
    setRoster(null);
    clearTaskCache();
    placementsState.value = undefined;
    placementsState.narrow = false;
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    await initI18n("zh-Hans");
  });

  it("hides core/tasks.board-find in TasksBasicPage when overridden", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: string) => {
      const url = new URL(input, location.origin);
      if (url.pathname === "/api/v1/tasks") {
        return Response.json({
          tasks: [
            {
              id: "todo_1",
              manager: "assistant",
              title: "Release checklist",
              phase: "idle",
              created_at: "2026-12-05T00:00:00Z",
              updated_at: "2026-12-05T00:00:00Z",
              done_at: null,
              quiet: false,
              agents: [],
            },
          ],
          total: 1,
        });
      }
      return Response.json({});
    }));

    act(() => root.render(<TasksBasicPage onToggleSidebar={() => {}} />));
    await flush();
    expect(host.querySelector(`[data-ui-placement="${TASKS_BOARD_FIND}"]`)).not.toBeNull();

    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TASKS_BOARD_TOOLBAR_REGION),
        entries: [{ id: uIPlacementID(TASKS_BOARD_FIND), visibility: "hidden" }],
      },
    ]);
    act(() => root.render(<TasksBasicPage onToggleSidebar={() => {}} />));
    await flush();
    expect(host.querySelector(`[data-ui-placement="${TASKS_BOARD_FIND}"]`)).toBeNull();
  });

  it("pins done-check and refresh in TaskDetailView while tucking handoff and keeping Done + More protected", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: string) => {
      const url = new URL(input, location.origin);
      if (url.pathname === "/api/v1/tasks/todo_p53") {
        const detail: TaskDetailsResponse = {
          task: {
            id: taskID("todo_p53"),
            manager: taskManagerID("assistant"),
            title: "Ship Phase 5-3",
            notes: "",
            phase: "idle",
            created_at: "2026-12-05T00:00:00Z",
            updated_at: "2026-12-05T00:00:00Z",
            done_at: null,
            quiet: false,
            agents: [],
          },
          criteria: [],
          rounds: [],
          decisions: [],
          links: [],
          gates: [],
          handoffs: [],
        };
        return Response.json(detail);
      }
      if (url.pathname === "/api/v1/tasks/todo_p53/timeline") {
        return Response.json({ id: "todo_p53", manager: "assistant", events: [] });
      }
      return Response.json({});
    }));

    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TASKS_DETAIL_TOOLBAR_REGION),
        entries: [
          { id: uIPlacementID(TASKS_DONE_CHECK), visibility: "pinned" },
          { id: uIPlacementID(TASKS_REFRESH), visibility: "pinned" },
          { id: uIPlacementID(TASKS_HANDOFF), visibility: "more" },
        ],
      },
    ]);

    act(() => root.render(<TaskDetailView taskId="todo_p53" manager="assistant" canWrite />));
    await flush();

    const bar = host.querySelector<HTMLElement>('[data-testid="task-detail-sticky-actions"]')!;
    expect(bar.querySelector(`[data-ui-placement="${TASKS_DONE_CHECK}"]`)).not.toBeNull();
    expect(bar.querySelector(`[data-ui-placement="${TASKS_REFRESH}"]`)).not.toBeNull();
    expect(bar.querySelector('[data-testid="task-hand-over"]')).toBeNull();
    // Host-protected primary Done action + ⋯ trigger stay visible.
    expect(bar.querySelector('[data-testid="task-toggle-done"]')).not.toBeNull();
    const moreWrap = bar.querySelector<HTMLElement>('[data-testid="task-detail-more-menu"]');
    expect(moreWrap?.dataset.uiProtected).toBe("true");

    // Clicking ⋯ reveals tucked Hand off along with Quiet and Delete.
    act(() => moreWrap!.querySelector("button")!.click());
    await flush();
    expect(document.body.textContent).toContain(t("tasks-core.action_hand_over"));
  });

  it("governs TaskDeliverables and TaskWatchInfo via core/tasks.open-deliverables and core/tasks.watch-info", async () => {
    const todo = {
      id: "todo_deliv",
      title: "Deliverable task",
      created_at: "2026-12-05T00:00:00Z",
      updated_at: "2026-12-05T00:00:00Z",
      goal_review: {
        text: "Delivered PR #1",
        artifacts: [{ kind: "pr" as const, url: "https://github.com/nwverse/persona/pull/1" }],
      },
    };
    const watch = {
      trigger: "exit_code" as const,
      exit_code: 0,
      command: "echo ok",
      machine: "mac",
      interval_s: 60,
      timeout_s: 600,
      risk: "low" as const,
      park_at: "2026-12-05T00:00:00Z",
    };

    act(() => {
      root.render(
        <div>
          <TaskDeliverables todo={todo} />
          <TaskWatchInfo todo={todo} watch={watch} expanded />
        </div>,
      );
    });
    await flush();
    expect(host.querySelector(`[data-ui-placement="${TASKS_OPEN_DELIVERABLES}"]`)).not.toBeNull();
    expect(host.querySelector(`[data-ui-placement="${TASKS_WATCH_INFO}"]`)).not.toBeNull();

    placementsState.value = makeSnapshot([
      {
        scope: uIPlacementScope("web:regular"),
        region_id: uIPlacementRegionID(TASKS_DETAIL_TOOLBAR_REGION),
        entries: [
          { id: uIPlacementID(TASKS_OPEN_DELIVERABLES), visibility: "hidden" },
          { id: uIPlacementID(TASKS_WATCH_INFO), visibility: "hidden" },
        ],
      },
    ]);
    act(() => {
      root.render(
        <div>
          <TaskDeliverables todo={todo} />
          <TaskWatchInfo todo={todo} watch={watch} expanded />
        </div>,
      );
    });
    await flush();
    expect(host.querySelector(`[data-ui-placement="${TASKS_OPEN_DELIVERABLES}"]`)).toBeNull();
    expect(host.querySelector(`[data-ui-placement="${TASKS_WATCH_INFO}"]`)).toBeNull();
  });
});
