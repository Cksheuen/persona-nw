// @vitest-environment jsdom
// Owner calendar request 5: the day split's "Today's work" list and dragging a row onto the timed axis schedules a
// default-length block through the same onMove(path).
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { axisY, planAxis, type AxisPlan } from "../../lib/todo-calendar";
import type { PersonalTodo } from "./api";
import { TodayWorkList, useListAxisDrag } from "./TodayWorkList";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const day = new Date(2026, 11, 9).getTime(); // local 2026-12-09
const at = (hour: number, minute = 0) => new Date(2026, 11, 9, hour, minute).getTime();
const item = (id: string): PersonalTodo => ({ id, title: id, created_at: "", updated_at: "" });

let host: HTMLDivElement;
let root: Root;

function pointer(target: EventTarget, type: string, clientY: number) {
  const e = new PointerEvent(type, { clientX: 100, clientY, pointerId: 1, button: 0, pointerType: "mouse", bubbles: true, cancelable: true });
  act(() => void target.dispatchEvent(e));
}

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.restoreAllMocks();
});

describe("TodayWorkList", () => {
  it("renders the dated and undated groups' rows", () => {
    act(() =>
      root.render(
        <TodayWorkList
          dated={[item("dated-one")]}
          undated={[item("undated-one"), item("undated-two")]}
          onOpen={() => {}}
          onToggleDone={() => {}}
          onRowPointerDown={() => {}}
        />,
      ),
    );
    expect(host.querySelector('[data-testid="today-work"]')).not.toBeNull();
    expect([...host.querySelectorAll('[data-testid="today-work-row"]')].map((r) => r.getAttribute("data-todo-id"))).toEqual([
      "dated-one",
      "undated-one",
      "undated-two",
    ]);
  });

  it("shows the empty state when there is nothing to schedule", () => {
    act(() => root.render(<TodayWorkList dated={[]} undated={[]} onOpen={() => {}} onToggleDone={() => {}} onRowPointerDown={() => {}} />));
    expect(host.querySelector('[data-testid="today-work-row"]')).toBeNull();
    expect(host.querySelector('[data-testid="today-work"]')!.textContent).toBeTruthy();
  });
});

describe("useListAxisDrag", () => {
  it("schedules a dragged row at the snapped axis time", () => {
    const now = new Date(2026, 11, 9, 9).getTime();
    const plan: AxisPlan = planAxis([day], [], now);
    const planRef = { current: plan };
    const onSchedule = vi.fn();
    function Harness() {
      const drag = useListAxisDrag(planRef, onSchedule);
      return (
        <div>
          <div data-drop="axis" data-day={String(day)} data-testid="axis" />
          <button type="button" data-testid="row" onPointerDown={(ev) => drag.start(item("work"), ev)} />
          {drag.hover && <span data-testid="hover">{String(drag.hover.at)}</span>}
        </div>
      );
    }
    act(() => root.render(<Harness />));
    const axis = host.querySelector<HTMLElement>('[data-testid="axis"]')!;
    axis.getBoundingClientRect = () => ({ top: 0, bottom: 200, left: 0, right: 400, width: 400, height: 200, x: 0, y: 0, toJSON() {} }) as DOMRect;
    document.elementFromPoint = () => axis;

    const y = axisY(plan, 14 * 60 + 7); // 14:07 → nearest quarter 14:00
    pointer(host.querySelector('[data-testid="row"]')!, "pointerdown", 100);
    pointer(window, "pointermove", 110); // past the slop: the drag begins
    expect(host.querySelector('[data-testid="hover"]')).not.toBeNull();
    pointer(window, "pointermove", y);
    pointer(window, "pointerup", y);

    expect(onSchedule).toHaveBeenCalledTimes(1);
    expect(onSchedule).toHaveBeenCalledWith(expect.objectContaining({ id: "work" }), at(14, 0));
  });

  it("does not schedule on a press and release without a drag", () => {
    const plan: AxisPlan = planAxis([day], [], new Date(2026, 11, 9, 9).getTime());
    const planRef = { current: plan };
    const onSchedule = vi.fn();
    function Harness() {
      const drag = useListAxisDrag(planRef, onSchedule);
      return <button type="button" data-testid="row" onPointerDown={(ev) => drag.start(item("work"), ev)} />;
    }
    act(() => root.render(<Harness />));
    pointer(host.querySelector('[data-testid="row"]')!, "pointerdown", 100);
    pointer(window, "pointerup", 100);
    expect(onSchedule).not.toHaveBeenCalled();
  });
});
