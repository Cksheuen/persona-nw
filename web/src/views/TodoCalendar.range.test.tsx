// @vitest-environment jsdom
// Owner calendar request 5: pointer-down-drag on empty axis space selects a 15-minute range and adds a timed to-do with
// a start and an end; a plain click still adds one slot; timed to-dos with end_at draw as blocks whose bottom edge
// resizes them; and timedOnly (the day split) drops the All day row and the undated footer.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from "vitest";
import { axisY, calendarEntries, planAxis, type DuePatch } from "../lib/todo-calendar";
import type { Todo } from "../lib/todos";
import { TodoCalendar, type CalendarSlot } from "./TodoCalendar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const day = new Date(2026, 10, 12).getTime();
const at = (hour: number, minute = 0, d = 12) => new Date(2026, 10, d, hour, minute).getTime();
const iso = (ms: number) => new Date(ms).toISOString();
const todo = (id: string, extra: Partial<Todo> = {}): Todo => ({ id, title: id, agents: [], ...extra }) as Todo;
// The component draws the full 24-hour grid (finding 3), so the helper plan must match that geometry.
const planFor = (todos: Todo[]) => planAxis([day], calendarEntries(todos, { showDone: false, from: day, to: day + 86_400_000, now: Date.now() }), Date.now(), { showAllHours: true });
const yOf = (todos: Todo[], minutes: number) => axisY(planFor(todos), minutes);

let host: HTMLDivElement;
let root: Root;
let onMove: Mock<(id: string, patch: DuePatch) => Promise<unknown>>;
let onOpen: Mock<(id: string) => void>;
let onAdd: Mock<(slot: CalendarSlot) => void>;

function draw(todos: Todo[], opts: { timedOnly?: boolean; selectedId?: string } = {}) {
  act(() =>
    root.render(
      <TodoCalendar
        todos={todos}
        lookup={() => undefined}
        mode="day"
        anchor={day}
        showDone={false}
        timedOnly={opts.timedOnly}
        selectedId={opts.selectedId}
        onMode={() => {}}
        onAnchor={() => {}}
        onShowDone={() => {}}
        onOpen={onOpen}
        onAdd={onAdd}
        onShowList={() => {}}
        onMove={onMove}
      />,
    ),
  );
}

function place(el: Element, top: number) {
  el.getBoundingClientRect = () => ({ top, bottom: top + 2000, left: 0, right: 400, width: 400, height: 2000, x: 0, y: top, toJSON() {} }) as DOMRect;
}
function pointer(target: EventTarget, type: string, clientY: number, extra: PointerEventInit = {}) {
  const e = new PointerEvent(type, { clientX: 100, clientY, pointerId: 1, button: 0, pointerType: "mouse", bubbles: true, cancelable: true, ...extra });
  act(() => void target.dispatchEvent(e));
}
function clickAt(el: Element, clientY: number) {
  act(() => void el.dispatchEvent(new MouseEvent("click", { clientX: 100, clientY, bubbles: true, cancelable: true })));
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  vi.setSystemTime(at(9));
  window.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as unknown as typeof window.matchMedia;
  document.elementFromPoint = () => null;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  onMove = vi.fn(async () => {});
  onOpen = vi.fn<(id: string) => void>();
  onAdd = vi.fn<(slot: CalendarSlot) => void>();
});

afterEach(() => {
  act(() => void vi.runOnlyPendingTimers());
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

describe("range selection on the axis", () => {
  // Two line entries keep the 14:00 and 15:00 hours real segments instead of thin empty bands.
  const todos = [todo("x", { due_at: iso(at(14)) }), todo("y", { due_at: iso(at(15)) })];

  it("drags across the axis and adds a snapped range with a start and an end", () => {
    draw(todos);
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column, 0);
    const y0 = yOf(todos, 14 * 60 + 5); // 14:05
    const y1 = yOf(todos, 15 * 60 + 40); // 15:40

    pointer(column, "pointerdown", y0);
    pointer(window, "pointermove", y0 + 10); // past the slop: the range is live
    expect(host.querySelector('[data-testid="todo-calendar-range"]')).not.toBeNull();
    pointer(window, "pointermove", y1);
    pointer(window, "pointerup", y1);

    expect(onAdd).toHaveBeenCalledTimes(1);
    expect(onAdd).toHaveBeenCalledWith({ day, at: at(14, 0), endAt: at(15, 45) });

    // the click the drag ends with must not add a second, one-slot to-do
    clickAt(column, y1);
    expect(onAdd).toHaveBeenCalledTimes(1);
  });

  it("a click without a drag adds one slot snapped to 30 minutes", () => {
    draw(todos);
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column, 0);
    const y = yOf(todos, 14 * 60 + 22);
    pointer(column, "pointerdown", y);
    pointer(window, "pointerup", y);
    clickAt(column, y);
    expect(onAdd).toHaveBeenCalledTimes(1);
    expect(onAdd).toHaveBeenCalledWith({ day, at: at(14, 0) });
  });

  it("does not start a range when the press begins on a block", () => {
    const blockTodos = [todo("b", { due_at: iso(at(10)), end_at: iso(at(11)) })];
    draw(blockTodos);
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    const block = host.querySelector<HTMLElement>('[data-testid="todo-calendar-block"][data-todo-id="b"]')!;
    place(column, 0);
    place(block, yOf(blockTodos, 10 * 60));
    pointer(block, "pointerdown", yOf(blockTodos, 10 * 60) + 10);
    pointer(window, "pointermove", yOf(blockTodos, 10 * 60) + 40);
    pointer(window, "pointerup", yOf(blockTodos, 10 * 60) + 40);
    expect(onAdd).not.toHaveBeenCalled();
  });
});

describe("duration blocks", () => {
  it("draws an end_at to-do as a block with its time range and a resize handle", () => {
    draw([todo("b", { due_at: iso(at(10)), end_at: iso(at(11)) })]);
    const block = host.querySelector<HTMLElement>('[data-testid="todo-calendar-block"][data-todo-id="b"]')!;
    expect(block).not.toBeNull();
    expect(block.textContent).toMatch(/10:00/);
    expect(block.textContent).toMatch(/11:00/);
    expect(block.querySelector("[data-resize-handle]")).not.toBeNull();
  });

  it("highlights the selected block's whole time range with the accent ring", () => {
    const blockTodos = [todo("b", { due_at: iso(at(10)), end_at: iso(at(11)) })];
    draw(blockTodos, { selectedId: "b" });
    const block = host.querySelector<HTMLElement>('[data-testid="todo-calendar-block"][data-todo-id="b"]')!;
    expect(block.className).toContain("ring-2");
    expect(block.className).toContain("ring-accent");
  });

  it("dragging the resize handle saves a patch with the same start and the snapped new end", async () => {
    const todos = [todo("b", { due_at: iso(at(10)), end_at: iso(at(11)) })];
    draw(todos);
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    const handle = host.querySelector<HTMLElement>('[data-testid="todo-calendar-block"][data-todo-id="b"] [data-resize-handle]')!;
    place(column, 0);
    const yEnd = yOf(todos, 12 * 60 + 30);
    pointer(handle, "pointerdown", 0);
    pointer(window, "pointermove", yEnd);
    pointer(window, "pointerup", yEnd);
    expect(onMove).toHaveBeenCalledWith("b", { due_at: iso(at(10)), end_at: iso(at(12, 30)) });
    await act(async () => {});
  });

  it("timedOnly hides the All day row and the undated footer but keeps blocks", () => {
    draw(
      [
        todo("timed", { due_at: iso(at(10)), end_at: iso(at(11)) }),
        todo("day", { due_date: "2026-11-12" }),
        todo("undated"),
      ],
      { timedOnly: true },
    );
    expect(host.querySelector('[data-testid="todo-calendar-all-day"]')).toBeNull();
    expect(host.querySelector('[data-testid="todo-calendar-undated"]')).toBeNull();
    expect(host.querySelector('[data-testid="todo-calendar-block"][data-todo-id="timed"]')).not.toBeNull();

    draw([todo("day", { due_date: "2026-11-12" }), todo("undated")]);
    expect(host.querySelector('[data-testid="todo-calendar-all-day"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="todo-calendar-undated"]')).not.toBeNull();
  });
});
