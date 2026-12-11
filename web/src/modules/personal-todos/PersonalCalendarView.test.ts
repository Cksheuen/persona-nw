// @vitest-environment jsdom
// D3 (#24893): the module's calendar entries as the To-dos calendar's to-dos, a move, and the address's level and day.
import { afterEach, describe, expect, it } from "vitest";
import type { PersonalCalendarEntry, PersonalTodo } from "./api";
import { entryTodo, itemToCalendarEntry, movedEntry } from "./PersonalCalendarView";
import { selectTodayWork } from "./TodayWorkList";
import { calendarDayAt, calendarModeAt, saveCalendarMode } from "./sections";

const timed: PersonalCalendarEntry = { id: "todo_1", title: "Dentist", day: "2026-12-08", due_at: "2026-12-08T09:30:00Z", end_at: "2026-12-08T10:30:00Z", all_day: false, done: false, reminding: true };
const allDay: PersonalCalendarEntry = { id: "todo_2", title: "Pay rent", day: "2026-12-09", all_day: true, done: true, reminding: false };

const item = (id: string, extra: Partial<PersonalTodo> = {}): PersonalTodo => ({
  id, title: id, created_at: "2026-12-01T00:00:00Z", updated_at: "2026-12-01T00:00:00Z", ...extra,
});
const day = new Date(2026, 11, 9, 12, 0).getTime(); // local 2026-12-09

afterEach(() => localStorage.clear());

describe("entryTodo", () => {
  it("puts a timed entry at its moment and an all-day one on its day, done and reminding as read", () => {
    expect(entryTodo(timed)).toMatchObject({ id: "todo_1", due_at: "2026-12-08T09:30:00Z", due_date: null, done_at: null, item_type: "personal" });
    expect(entryTodo(timed).remind_at).toBeTruthy();
    expect(entryTodo(allDay)).toMatchObject({ due_at: null, due_date: "2026-12-09", remind_at: null });
    expect(entryTodo(allDay).done_at).toBeTruthy();
    expect(entryTodo(allDay, "beta").manager).toBe("beta");
  });

  it("maps a block end to the todo and drops an end on an all-day entry", () => {
    expect(entryTodo(timed).end_at).toBe("2026-12-08T10:30:00Z");
    expect(entryTodo({ ...allDay, end_at: "2026-12-09T23:00:00Z" }).end_at).toBeNull();
  });
});

describe("movedEntry", () => {
  it("makes a moment or a day of a move", () => {
    expect(movedEntry(allDay, { due_at: "2026-12-10T08:00:00Z" })).toMatchObject({ all_day: false, due_at: "2026-12-10T08:00:00Z" });
    expect(movedEntry(timed, { due_date: "2026-12-11" })).toMatchObject({ all_day: true, due_at: null, end_at: null, day: "2026-12-11" });
  });

  it("carries the block end on a moment move and keeps it when the patch omits it", () => {
    const moved = movedEntry(timed, { due_at: "2026-12-10T08:00:00Z", end_at: "2026-12-10T09:00:00Z" });
    expect(moved).toMatchObject({ all_day: false, day: "2026-12-10", end_at: "2026-12-10T09:00:00Z" });
    const movedWithoutEnd = movedEntry(timed, { due_at: "2026-12-10T08:00:00Z" });
    expect(movedWithoutEnd.end_at).toBe("2026-12-08T10:30:00Z");
  });
});

describe("itemToCalendarEntry", () => {
  it("shows a timed item as a block and a time-less one all day on its date or the anchor day", () => {
    const timedItem = item("a", { due_at: "2026-12-09T09:00:00Z", end_at: "2026-12-09T10:00:00Z", remind_at: "2026-12-09T08:55:00Z" });
    expect(itemToCalendarEntry(timedItem, day)).toMatchObject({ id: "a", all_day: false, due_at: "2026-12-09T09:00:00Z", end_at: "2026-12-09T10:00:00Z", reminding: true });
    const dated = item("b", { due_date: "2026-12-09" });
    expect(itemToCalendarEntry(dated, day)).toMatchObject({ all_day: true, due_at: null, end_at: null, day: "2026-12-09" });
    const undated = item("c");
    expect(itemToCalendarEntry(undated, day)).toMatchObject({ all_day: true, day: "2026-12-09" });
  });
});

describe("selectTodayWork", () => {
  const now = new Date(2026, 11, 9, 8, 0).getTime();

  it("groups the day's date-only items and undated open ones", () => {
    const work = selectTodayWork([
      item("dated-today", { due_date: "2026-12-09" }),
      item("undated"),
      item("dated-other", { due_date: "2026-12-10" }),
      item("timed-today", { due_at: "2026-12-09T15:00:00Z" }),
      item("done", { due_date: "2026-12-09", done_at: "2026-12-09T07:00:00Z" }),
      item("someday", { due_date: "2026-12-09", someday_until: "2026-12-20T00:00:00Z" }),
      item("someday-past", { due_date: "2026-12-09", someday_until: "2026-12-01T00:00:00Z" }),
    ], day, now);
    expect(work.dated.map((i) => i.id)).toEqual(["dated-today", "someday-past"]);
    expect(work.undated.map((i) => i.id)).toEqual(["undated"]);
  });
});

describe("the calendar's address", () => {
  it("reads the level and day from the address, else the level last used and today", () => {
    expect(calendarModeAt(["calendar", "week", "2026-12-09"])).toBe("week");
    expect(calendarModeAt(["calendar"])).toBe("month");
    saveCalendarMode("year");
    expect(calendarModeAt(["calendar"])).toBe("year");
    expect(calendarModeAt(["calendar", "fortnight"])).toBe("year");
    expect(new Date(calendarDayAt(["calendar", "day", "2026-12-09"])).getDate()).toBe(9);
    const now = new Date(2026, 11, 7, 15, 30).getTime();
    expect(new Date(calendarDayAt(["calendar"], now)).getHours()).toBe(0);
  });
});
