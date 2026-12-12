// @vitest-environment jsdom
// Owner request 2b: drag-select and click on the empty axis open a light create popover anchored to the selection,
// instead of navigating to the full form. It prefills start/end, Enter saves through onCreateDraft with due_at/end_at
// moments, Esc cancels and removes the draft block, and end < start is validated.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi, type Mock } from "vitest";
import { axisY, calendarEntries, planAxis } from "../lib/todo-calendar";
import { TodoCalendar, type CalendarDraftInput, type CalendarSlot } from "./TodoCalendar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const day = new Date(2026, 10, 12).getTime();
const at = (hour: number, minute = 0) => new Date(2026, 10, 12, hour, minute).getTime();
// Empty day: every hour is a real 40 px row (the same showAllHours plan the component builds).
const planFor = () => planAxis([day], calendarEntries([], { showDone: false, from: day, to: day + 86_400_000, now: at(9) }), at(9), { showAllHours: true });
const yOf = (minutes: number) => axisY(planFor(), minutes);

let host: HTMLDivElement;
let root: Root;
let onAdd: Mock<(slot: CalendarSlot) => void>;
let onCreateDraft: Mock<(input: CalendarDraftInput) => void | boolean | Promise<void | boolean>>;

function draw() {
  act(() =>
    root.render(
      <TodoCalendar
        todos={[]}
        lookup={() => undefined}
        mode="day"
        anchor={day}
        showDone={false}
        timedOnly
        onMode={() => {}}
        onAnchor={() => {}}
        onShowDone={() => {}}
        onOpen={() => {}}
        onAdd={onAdd}
        onCreateDraft={onCreateDraft}
        onShowList={() => {}}
        onMove={async () => {}}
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
function setValue(el: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
  act(() => {
    setter?.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
  });
}
function popover(): HTMLElement {
  const el = document.body.querySelector<HTMLElement>('[data-testid="todo-calendar-draft-popover"]');
  if (!el) throw new Error("draft popover not open");
  return el;
}
async function flush() {
  for (let i = 0; i < 5; i++) await act(async () => Promise.resolve());
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  vi.setSystemTime(at(9));
  window.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as unknown as typeof window.matchMedia;
  document.elementFromPoint = () => null;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  onAdd = vi.fn<(slot: CalendarSlot) => void>();
  onCreateDraft = vi.fn(async () => true);
});

afterEach(() => {
  act(() => void vi.runOnlyPendingTimers());
  act(() => root.unmount());
  host.remove();
  document.body.querySelectorAll('[data-testid="todo-calendar-draft-popover"]').forEach((n) => n.remove());
  vi.useRealTimers();
});

describe("axis draft popover", () => {
  it("opens on drag-select with the snapped start/end prefilled and keeps a draft block", () => {
    draw();
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column, 0);
    const y0 = yOf(14 * 60 + 5);
    const y1 = yOf(15 * 60 + 40);

    pointer(column, "pointerdown", y0);
    pointer(window, "pointermove", y0 + 10);
    expect(host.querySelector('[data-testid="todo-calendar-range"]')).not.toBeNull();
    pointer(window, "pointermove", y1);
    pointer(window, "pointerup", y1);
    clickAt(column, y1);

    const pop = popover();
    expect(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-start"]')!.value).toBe("14:00");
    expect(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-end"]')!.value).toBe("15:45");
    expect(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-title"]')!.value).toBe("");
    expect(host.querySelector('[data-testid="todo-calendar-draft-block"]')).not.toBeNull();
    expect(onCreateDraft).not.toHaveBeenCalled();
    expect(onAdd).not.toHaveBeenCalled();
  });

  it("saves on Enter in the title with the right moments and closes without calling onAdd", async () => {
    draw();
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column, 0);
    pointer(column, "pointerdown", yOf(14 * 60 + 5));
    pointer(window, "pointermove", yOf(14 * 60 + 15));
    pointer(window, "pointermove", yOf(15 * 60 + 40));
    pointer(window, "pointerup", yOf(15 * 60 + 40));
    clickAt(column, yOf(15 * 60 + 40));

    const title = popover().querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-title"]')!;
    setValue(title, "Write the report");
    await act(async () => {
      title.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
      await Promise.resolve();
    });
    await flush();

    expect(onCreateDraft).toHaveBeenCalledTimes(1);
    expect(onCreateDraft).toHaveBeenCalledWith({
      title: "Write the report",
      notes: undefined,
      startAt: at(14, 0),
      endAt: at(15, 45),
    });
    expect(onAdd).not.toHaveBeenCalled();
    expect(document.body.querySelector('[data-testid="todo-calendar-draft-popover"]')).toBeNull();
    expect(host.querySelector('[data-testid="todo-calendar-draft-block"]')).toBeNull();
  });

  it("Esc cancels and removes the draft selection without saving", () => {
    draw();
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column, 0);
    pointer(column, "pointerdown", yOf(14 * 60 + 5));
    pointer(window, "pointermove", yOf(14 * 60 + 15));
    pointer(window, "pointerup", yOf(15 * 60 + 40));
    clickAt(column, yOf(15 * 60 + 40));
    popover();

    act(() => window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })));

    expect(document.body.querySelector('[data-testid="todo-calendar-draft-popover"]')).toBeNull();
    expect(host.querySelector('[data-testid="todo-calendar-draft-block"]')).toBeNull();
    expect(onCreateDraft).not.toHaveBeenCalled();
  });

  it("opens on a plain click with a 30-minute start and a one-hour end", () => {
    draw();
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column, 0);
    const y = yOf(14 * 60 + 22);
    pointer(column, "pointerdown", y);
    pointer(window, "pointerup", y);
    clickAt(column, y);

    const pop = popover();
    expect(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-start"]')!.value).toBe("14:00");
    expect(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-end"]')!.value).toBe("15:00");
  });

  it("validates end >= start and keeps the popover open on a failed save", async () => {
    onCreateDraft.mockImplementation(async () => false);
    draw();
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column, 0);
    pointer(column, "pointerdown", yOf(14 * 60 + 5));
    pointer(window, "pointermove", yOf(14 * 60 + 15));
    pointer(window, "pointerup", yOf(15 * 60 + 40));
    clickAt(column, yOf(15 * 60 + 40));
    const pop = popover();
    const title = pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-title"]')!;
    const end = pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-end"]')!;
    const save = pop.querySelector<HTMLButtonElement>('[data-testid="todo-calendar-draft-save"]')!;
    setValue(title, "Plan");
    setValue(end, "13:00");

    expect(pop.querySelector('[data-testid="todo-calendar-draft-error"]')?.textContent).toBeTruthy();
    expect(save.disabled).toBe(true);
    act(() => save.click());
    await flush();
    expect(onCreateDraft).not.toHaveBeenCalled();
    expect(document.body.querySelector('[data-testid="todo-calendar-draft-popover"]')).not.toBeNull();

    setValue(end, "16:00");
    expect(pop.querySelector('[data-testid="todo-calendar-draft-error"]')).toBeNull();
    expect(save.disabled).toBe(false);
    act(() => save.click());
    await flush();
    expect(onCreateDraft).toHaveBeenCalledTimes(1);
    // the page reported failure (false): the popover stays open for a retry
    expect(document.body.querySelector('[data-testid="todo-calendar-draft-popover"]')).not.toBeNull();
  });

  it("cancels on outside press only while the title is empty, and via Cancel", () => {
    draw();
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column, 0);
    pointer(column, "pointerdown", yOf(14 * 60 + 5));
    pointer(window, "pointermove", yOf(14 * 60 + 15));
    pointer(window, "pointerup", yOf(15 * 60 + 40));
    clickAt(column, yOf(15 * 60 + 40));
    let pop = popover();

    act(() => document.body.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, cancelable: true })));
    expect(document.body.querySelector('[data-testid="todo-calendar-draft-popover"]')).toBeNull();

    // Reopen; a typed title survives an outside press.
    pointer(column, "pointerdown", yOf(16 * 60));
    pointer(window, "pointermove", yOf(16 * 60 + 10));
    pointer(window, "pointerup", yOf(17 * 60));
    clickAt(column, yOf(17 * 60));
    pop = popover();
    setValue(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-title"]')!, "Keep me");
    act(() => document.body.dispatchEvent(new PointerEvent("pointerdown", { bubbles: true, cancelable: true })));
    expect(document.body.querySelector('[data-testid="todo-calendar-draft-popover"]')).not.toBeNull();

    act(() => pop.querySelector<HTMLButtonElement>('[data-testid="todo-calendar-draft-cancel"]')!.click());
    expect(document.body.querySelector('[data-testid="todo-calendar-draft-popover"]')).toBeNull();
    expect(host.querySelector('[data-testid="todo-calendar-draft-block"]')).toBeNull();
  });

  it("keeps a midnight-crossing end on the next day: a 23:30 click prefills 00:30 and saves both moments", async () => {
    draw();
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column, 0);
    // Just past 23:30 so the 30-minute click snap lands on 23:30; the default block is one hour -> 00:30 next day.
    const y = yOf(23 * 60 + 35);
    pointer(column, "pointerdown", y);
    pointer(window, "pointerup", y);
    clickAt(column, y);

    const pop = popover();
    expect(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-start"]')!.value).toBe("23:30");
    expect(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-end"]')!.value).toBe("00:30");
    expect(pop.querySelector('[data-testid="todo-calendar-draft-error"]')).toBeNull();
    const save = pop.querySelector<HTMLButtonElement>('[data-testid="todo-calendar-draft-save"]')!;
    expect(save.disabled).toBe(true); // the title is still empty

    setValue(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-title"]')!, "Late call");
    expect(save.disabled).toBe(false);
    act(() => save.click());
    await flush();

    expect(onCreateDraft).toHaveBeenCalledTimes(1);
    expect(onCreateDraft).toHaveBeenCalledWith({
      title: "Late call",
      notes: undefined,
      startAt: at(23, 30),
      endAt: new Date(2026, 10, 13, 0, 30).getTime(),
    });
  });

  it("reads a 00:00 end after a 23:00 start as next-day midnight rather than end-before-start", () => {
    draw();
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column, 0);
    const y = yOf(23 * 60 + 22); // snaps to 23:00; one-hour block ends at 00:00
    pointer(column, "pointerdown", y);
    pointer(window, "pointerup", y);
    clickAt(column, y);

    const pop = popover();
    expect(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-start"]')!.value).toBe("23:00");
    expect(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-end"]')!.value).toBe("00:00");
    expect(pop.querySelector('[data-testid="todo-calendar-draft-error"]')).toBeNull();
    setValue(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-title"]')!, "Midnight");
    expect(pop.querySelector<HTMLButtonElement>('[data-testid="todo-calendar-draft-save"]')!.disabled).toBe(false);
  });

  it("carries the typed title/note to a second selection and re-keys the time fields to the new range", async () => {
    draw();
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column, 0);
    const drag = (y0: number, y1: number) => {
      pointer(column, "pointerdown", y0);
      pointer(window, "pointermove", y0 + 10);
      pointer(window, "pointermove", y1);
      pointer(window, "pointerup", y1);
      // The browser's trailing click after a drag is swallowed by the axis; dispatch it so the swallow guard does not
      // eat the later Save click.
      clickAt(column, y1);
    };

    drag(yOf(14 * 60 + 5), yOf(15 * 60 + 40));
    let pop = popover();
    setValue(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-title"]')!, "First title");
    setValue(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-note"]')!, "First note");

    // A second drag while the typed popover is open: it must not be dismissed and must show the new range.
    drag(yOf(16 * 60 + 5), yOf(17 * 60));
    pop = popover();
    expect(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-start"]')!.value).toBe("16:00");
    expect(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-end"]')!.value).toBe("17:00");
    expect(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-title"]')!.value).toBe("First title");
    expect(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-note"]')!.value).toBe("First note");

    setValue(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-title"]')!, "Second title");
    act(() => pop.querySelector<HTMLButtonElement>('[data-testid="todo-calendar-draft-save"]')!.click());
    await flush();
    expect(onCreateDraft).toHaveBeenCalledTimes(1);
    expect(onCreateDraft).toHaveBeenCalledWith({
      title: "Second title",
      notes: "First note",
      startAt: at(16),
      endAt: at(17),
    });
  });

  it("saves on Enter from the note and time fields, and ignores a composing Enter", async () => {
    draw();
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column, 0);
    const y = yOf(14 * 60 + 22);
    pointer(column, "pointerdown", y);
    pointer(window, "pointerup", y);
    clickAt(column, y);
    const pop = popover();
    const title = pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-title"]')!;
    const note = pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-note"]')!;
    setValue(title, "Enter works");

    // An IME composition Enter must not submit.
    await act(async () => {
      title.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true, isComposing: true }));
      await Promise.resolve();
    });
    await flush();
    expect(onCreateDraft).not.toHaveBeenCalled();

    // Enter in the single-line note saves with the note.
    setValue(note, "Bring the charger");
    await act(async () => {
      note.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
      await Promise.resolve();
    });
    await flush();
    expect(onCreateDraft).toHaveBeenCalledTimes(1);
    expect(onCreateDraft).toHaveBeenCalledWith({
      title: "Enter works",
      notes: "Bring the charger",
      startAt: at(14),
      endAt: at(15),
    });

    // Enter in a time field saves the edited end.
    onCreateDraft.mockClear();
    draw();
    const column2 = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column2, 0);
    const y2 = yOf(14 * 60 + 22);
    pointer(column2, "pointerdown", y2);
    pointer(window, "pointerup", y2);
    clickAt(column2, y2);
    const pop2 = popover();
    setValue(pop2.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-title"]')!, "Time enter");
    const end2 = pop2.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-end"]')!;
    setValue(end2, "16:30");
    await act(async () => {
      end2.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
      await Promise.resolve();
    });
    await flush();
    expect(onCreateDraft).toHaveBeenCalledWith({ title: "Time enter", notes: undefined, startAt: at(14), endAt: at(16, 30) });
  });

  it("closes on scroll while the title is empty, but stays and re-anchors once text is typed", () => {
    draw();
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    const scroller = host.querySelector<HTMLElement>('[data-drop-scroll]')!;
    place(column, 0);
    const open = () => {
      const y = yOf(14 * 60 + 22);
      pointer(column, "pointerdown", y);
      pointer(window, "pointerup", y);
      clickAt(column, y);
      return popover();
    };

    open();
    act(() => scroller.dispatchEvent(new Event("scroll", { bubbles: false })));
    expect(document.body.querySelector('[data-testid="todo-calendar-draft-popover"]')).toBeNull();

    const pop = open();
    setValue(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-title"]')!, "Typed title");
    const topBefore = pop.style.top;
    expect(topBefore).not.toBe("-9999px");

    // The column moved up with the scroll; the live rect must re-anchor the popover instead of closing it.
    place(column, -80);
    act(() => scroller.dispatchEvent(new Event("scroll", { bubbles: false })));
    const after = popover();
    expect(after).not.toBeNull();
    expect(after.style.top).not.toBe(topBefore);
    expect(after.style.top).not.toBe("-9999px");
  });

  it("re-enables Save when onSave rejects and keeps the popover open", async () => {
    onCreateDraft.mockImplementation(async () => {
      throw new Error("network down");
    });
    draw();
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column, 0);
    const y = yOf(14 * 60 + 22);
    pointer(column, "pointerdown", y);
    pointer(window, "pointerup", y);
    clickAt(column, y);
    const pop = popover();
    setValue(pop.querySelector<HTMLInputElement>('[data-testid="todo-calendar-draft-title"]')!, "Will retry");
    const save = pop.querySelector<HTMLButtonElement>('[data-testid="todo-calendar-draft-save"]')!;

    act(() => save.click());
    await flush();

    expect(popover()).not.toBeNull();
    expect(save.disabled).toBe(false);
    expect(save.getAttribute("aria-busy")).toBeNull();
  });

  it("returns focus to the column when the popover closes via Cancel", () => {
    draw();
    const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
    place(column, 0);
    const y = yOf(14 * 60 + 22);
    pointer(column, "pointerdown", y);
    pointer(window, "pointerup", y);
    clickAt(column, y);
    const pop = popover();

    act(() => pop.querySelector<HTMLButtonElement>('[data-testid="todo-calendar-draft-cancel"]')!.click());
    expect(document.body.querySelector('[data-testid="todo-calendar-draft-popover"]')).toBeNull();
    expect(document.activeElement).toBe(column);
  });

  it("clamps the popover width to the viewport width minus 16 px", () => {
    const widthDesc = Object.getOwnPropertyDescriptor(window, "innerWidth");
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 200 });
    try {
      draw();
      const column = host.querySelector<HTMLElement>('[data-testid="todo-calendar-column"]')!;
      place(column, 0);
      const y = yOf(14 * 60 + 22);
      pointer(column, "pointerdown", y);
      pointer(window, "pointerup", y);
      clickAt(column, y);
      expect(popover().style.width).toBe("184px");
    } finally {
      delete (window as unknown as { innerWidth?: number }).innerWidth;
      if (widthDesc) Object.defineProperty(window, "innerWidth", widthDesc);
    }
  });
});
