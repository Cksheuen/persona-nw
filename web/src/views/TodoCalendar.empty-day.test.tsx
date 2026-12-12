// @vitest-environment jsdom
// Regression for owner request 2a: in Day view an empty day used to collapse the whole axis into one 20 px band, so the
// hour lines and the click/drag area looked empty until the band was clicked. The full hour grid must render immediately
// on open and on every day change, with no interaction.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { TodoCalendar } from "./TodoCalendar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// A day that is not "today" so the moment line never hides an hour label; the bug is day-independent.
const day = new Date(2026, 10, 13).getTime();

let host: HTMLDivElement;
let root: Root;

function draw(todos: Parameters<typeof TodoCalendar>[0]["todos"] = []) {
  act(() =>
    root.render(
      <TodoCalendar
        todos={todos}
        lookup={() => undefined}
        mode="day"
        anchor={day}
        showDone={false}
        timedOnly
        onMode={() => {}}
        onAnchor={() => {}}
        onShowDone={() => {}}
        onOpen={() => {}}
        onAdd={() => {}}
        onCreateDraft={() => true}
        onShowList={() => {}}
        onMove={async () => {}}
      />,
    ),
  );
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  vi.setSystemTime(new Date(2026, 10, 12, 9, 0).getTime());
  window.matchMedia ??= ((q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} })) as unknown as typeof window.matchMedia;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

describe("empty day axis", () => {
  it("renders all 24 hour rows and their labels without any interaction", () => {
    draw();
    const lines = host.querySelectorAll('[data-testid="todo-calendar-hour-line"]');
    expect(lines).toHaveLength(24);
    const labels = host.querySelectorAll('[data-testid="todo-calendar-hour-label"]');
    // hour 0's label sits at y=0 and is intentionally dropped (it would be clipped half above the scroller); 1..23 show.
    expect(labels).toHaveLength(23);
    expect(host.querySelector('[data-testid="todo-calendar-hour-label"][data-hour="8"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="todo-calendar-hour-label"][data-hour="14"]')).not.toBeNull();
    // the empty run must not collapse into a single hatched band
    expect(host.querySelector('[data-testid="todo-calendar-band"]')).toBeNull();
    expect(host.querySelector('[data-testid="todo-calendar-column"]')).not.toBeNull();
  });

  it("keeps the full grid when the day changes to another empty day", () => {
    draw();
    expect(host.querySelectorAll('[data-testid="todo-calendar-hour-line"]')).toHaveLength(24);
    // Simulate the page turning to the next empty day via a fresh anchor (the Axis is keyed by day and remounts).
    act(() =>
      root.render(
        <TodoCalendar
          todos={[]}
          lookup={() => undefined}
          mode="day"
          anchor={day + 86_400_000}
          showDone={false}
          timedOnly
          onMode={() => {}}
          onAnchor={() => {}}
          onShowDone={() => {}}
          onOpen={() => {}}
          onAdd={() => {}}
          onCreateDraft={() => true}
          onShowList={() => {}}
          onMove={async () => {}}
        />,
      ),
    );
    expect(host.querySelectorAll('[data-testid="todo-calendar-hour-line"]')).toHaveLength(24);
    expect(host.querySelector('[data-testid="todo-calendar-band"]')).toBeNull();
  });
});
