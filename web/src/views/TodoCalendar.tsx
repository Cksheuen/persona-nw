// The to-dos as a calendar (#2029, docs/assistant/todos.md "Calendar"): a day, a week, a month or a year of those with a
// due date, drawn as the iPhone's after Apple's Calendar (#18857): a to-do is one line with its tick (a click marks it
// done, or open again, with Undo), red once overdue, faded once done. On the day and the week every to-do is in sight
// (#27121): each its own line in its hour, an hour as tall as its lines, a run of empty hours one thin band that opens.
// Clicking one opens it, clicking the empty axis makes a new one due there; those without a due date are counted under
// it, a click from the list. PersonalCalendarView keeps the mode and the day in the address.
// A to-do can be dragged to another time or day (#2045, useDrag below),
// saved at once. What goes where: lib/todo-calendar.ts; the lines and the popover: TodoCalendarParts.tsx; the month and
// the year: TodoCalendarMonth.tsx.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type MutableRefObject, type PointerEvent as ReactPointerEvent, type RefObject } from "react";
import { currentLanguage, t } from "../i18n";
import { repoGatePRLook } from "../features/tasks/repo-gate";
import { useTodoPreference } from "../features/tasks/todo-preferences";
import { lunarDay } from "../lib/calendar-lunar";
import {
  AXIS,
  DEFAULT_BLOCK_MINUTES,
  MORNING,
  axisMinutes,
  axisY,
  calendarDays,
  calendarEntries,
  calendarHeading,
  calendarRange,
  DROP_SNAP,
  dropOnAxis,
  dropOnDay,
  dropPatch,
  entriesOn,
  firstHour,
  lanes,
  minutesInto,
  movedTodo,
  planAxis,
  rangeOnAxis,
  resizePatch,
  sameDay,
  slotAt,
  startOfDay,
  stepAnchor,
  undatedCount,
  weekdayNames,
  weekendDays,
  weekStartDay,
  type AxisPlan,
  type AxisSegment,
  type CalendarDrop,
  type CalendarEntry,
  type CalendarMode,
  type DuePatch,
} from "../lib/todo-calendar";
import { here } from "../lib/hubs";
import { getState } from "../lib/store";
import { downloadDeadlines } from "../lib/todo-calendar-export";
import type { SessionLookup, Todo } from "../lib/todos";
import { PHONE, useMedia } from "../lib/viewport";
import { Menu, cx, useMenu, useNow, type MenuItem } from "../ui/atoms";
import { Icon } from "../ui/icons";
import { Segmented } from "./assistant/parts";
import { DayFigure, Month, Year, type MonthStyle } from "./TodoCalendarMonth";
import { AxisBlock, AxisLine, CalendarDraftPopover, EntryLine, FoldPopover, MorePill, clock, formatMonthDay, type CalendarDraftInput, type DragStart, type ResizeStart, type TickEntry } from "./TodoCalendarParts";

export type { CalendarDraftInput };

const GUTTER = 60;
/** Room the axis opens with above its first hour: that hour's label sits across its line and would be cut. */
const LABEL_ROOM = 12;
/** An hour's label is left out this close to the moment's capsule, in px. */
const NOW_ROOM = 16;
/** Lines a day's All day row shows (#27121): its to-dos, or one fewer and "N more to-dos"; the day's in two columns
 * where there is room. */
const ALL_DAY_LINES = { day: 6, week: 3 } as const;
/** A dragged to-do held this long over a band of empty hours opens it, in ms. */
const BAND_HOLD_MS = 500;
/** A band of empty hours: hatched, so it reads as hours pressed together. */
const BAND_LOOK = "repeating-linear-gradient(135deg, color-mix(in srgb, var(--ink-3) 14%, transparent) 0 1px, transparent 1px 7px)";

/** A touch drags after this long held still (before it, a swipe scrolls and turns pages); a mouse after MOVE_SLOP px. */
const HOLD_MS = 350;
const MOVE_SLOP = 5;
/** Within this many px of the axis's top or bottom edge, a drag scrolls it. */
const EDGE = 32;

/** The calendar's choices kept per device (#18857): the month's style, and the Chinese calendar's days in Simplified
 *  Chinese (on unless turned off). */
const MONTH_STYLE_KEY = "persona.todos.calendar.monthStyle";
const LUNAR_KEY = "persona.todos.calendar.lunar";
const readStyle = (v: string | null): MonthStyle => (v === "compact" ? "compact" : "stacked");
const readLunar = (v: string | null) => (v === "0" ? "0" : "1");

/** Where a new to-do made on the calendar is due: at `at`, or all day on `day` without it. A range drag adds `endAt`,
 * so the new to-do is a timed block of that length. */
export interface CalendarSlot {
  day: number;
  at?: number;
  endAt?: number;
}

/** A range selected on empty axis space, shown while the pointer is down. */
interface RangeSelection {
  day: number;
  startMin: number;
  endMin: number;
}

/** A range handed to the light create popover: the absolute moments and the block rect it anchors to. `col` is the
 * column element the selection was made in, so a scroll can re-measure the anchor and close can return focus to it. */
interface DraftSelection {
  day: number;
  startAt: number;
  endAt: number;
  anchorRect: DOMRect;
  col: HTMLElement;
}

/** The viewport rect of the block for `startAt`–`endAt` on `day`, at least MIN_BLOCK_HEIGHT tall; the popover anchors
 * to it and the persistent draft block is drawn at the same geometry. */
function axisSelectionRect(col: HTMLElement, plan: AxisPlan | null, day: number, startAt: number, endAt: number): DOMRect {
  const box = col.getBoundingClientRect();
  const top = plan ? axisY(plan, minutesInto(startAt, day)) : 0;
  const bottom = plan ? axisY(plan, minutesInto(endAt, day)) : AXIS.hour;
  return new DOMRect(box.left + 2, box.top + top, Math.max(1, box.width - 4), Math.max(MIN_BLOCK_HEIGHT, bottom - top));
}

/** Where an item dragged from the day's work list would land (the list drags without the calendar's own pointer). */
export interface ExternalDrop {
  day: number;
  at: number;
}

/** A block this minimum px tall even when its duration maps to less on the variable-height axis. */
const MIN_BLOCK_HEIGHT = 22;

/** A day of the month's to-dos, listed in a popover under its "N more to-dos" (FoldPopover). */
interface Fold {
  anchor: HTMLElement;
  title: string;
  ids: string[];
  day: number;
}

/** A day's head over the axis: its weekday, its figure (today's red disc) and the Chinese calendar's day. */
function DayHead({ day, name, now, weekend, lunar, onPick }: { day: number; name: string; now: number; weekend: boolean; lunar: boolean; onPick?: () => void }) {
  const inner = (
    <>
      <span className={cx("text-label", weekend ? "text-ink-3" : "text-ink-2")}>{name}</span>
      <DayFigure day={day} now={now} weekend={weekend} />
      {lunar && <span className="min-w-0 truncate text-submeta text-ink-3">{lunarDay(day)}</span>}
    </>
  );
  const cls = "flex min-w-0 items-center justify-center gap-1.5 border-l border-line px-1.5 py-1.5";
  return onPick ? (
    <button type="button" data-testid="todo-calendar-day-header" onClick={onPick} className={cx(cls, "hover:bg-hover")}>
      {inner}
    </button>
  ) : (
    <div data-testid="todo-calendar-day-header" className={cls}>
      {inner}
    </div>
  );
}

/** Hours from `from` to `to` (exclusive), as a set. */
const hoursOf = (from: number, to: number) => Array.from({ length: to - from }, (_, i) => from + i);

/** A day or a week on a time axis (#27121): the days' heads, the All day row (the day's six to-dos in two columns where
 * there is room, the week's three a day, past that "N more to-dos", which shows the row whole), then the hours. Every
 * timed to-do is a line of its own in its hour, the day's with its time at the end; an hour is as tall as the most lines
 * a day shown has in it, and past six it shows five and "N more to-dos", which opens the hour. A run of hours with
 * nothing due is one thin hatched band, opened by a click (or a to-do dragged and held over it). The moment is a red
 * line on today with its time in a red capsule, faint across the week's other days, between the to-dos of its hour
 * due before it and after it. Clicking the empty axis offers a new to-do due there. */
function Axis({
  days,
  entries,
  now,
  weekend,
  lunar,
  wide,
  selectedId,
  timedOnly,
  externalDrop,
  resizing,
  onOpen,
  onTick,
  onAdd,
  onCreateDraft,
  onPickDay,
  drag,
  onDrag,
  onResizeStart,
  planRef,
}: {
  days: number[];
  entries: CalendarEntry[];
  now: number;
  weekend: readonly number[];
  lunar: boolean;
  /** Room for the day's All day row in two columns. */
  wide: boolean;
  selectedId?: string;
  /** Day split: the All day row is omitted because the top list owns date-only and undated to-dos. */
  timedOnly?: boolean;
  /** A list-to-axis drag's landing spot, drawn as a preview block. */
  externalDrop?: ExternalDrop | null;
  /** A block being resized: its preview end. */
  resizing?: Resizing | null;
  onOpen: (id: string) => void;
  onTick?: TickEntry;
  onAdd: (slot: CalendarSlot) => void;
  /** When provided, click/drag on the empty axis opens the light create popover instead of calling `onAdd`. */
  onCreateDraft?: (input: CalendarDraftInput) => void | boolean | Promise<void | boolean>;
  onPickDay: (day: number) => void;
  drag: Dragging | null;
  onDrag?: DragStart;
  onResizeStart?: ResizeStart;
  /** Where the axis is laid out now, for a drag to read. */
  planRef: MutableRefObject<AxisPlan | null>;
}) {
  const scroller = useRef<HTMLDivElement>(null);
  const names = weekdayNames(new Date(days[0]).getDay(), false);
  const timed = useMemo(() => entries.filter((e) => !e.allDay), [entries]);
  const isWeekend = (d: number) => days.length > 1 && weekend.includes(new Date(d).getDay());
  const single = days.length === 1;
  // hours opened from a band, hours showing all their lines, the All day row whole: until the days change (the page
  // keys the axis by them)
  const [open, setOpen] = useState<ReadonlySet<number>>(() => new Set());
  const [full, setFull] = useState<ReadonlySet<number>>(() => new Set());
  const [allDayWhole, setAllDayWhole] = useState(false);
  // A click/drag selection awaiting the light create popover; the block stays drawn until Save/Esc/Cancel.
  const [draft, setDraft] = useState<DraftSelection | null>(null);
  // Title/note live here rather than in the popover: a second selection re-keys the popover (its times reset) while the
  // typed text carries over to the new range (review round 2 finding 2).
  const [draftTitle, setDraftTitle] = useState("");
  const [draftNote, setDraftNote] = useState("");
  // The day columns, for returning focus to the column that opened the popover.
  const columnRefs = useRef(new Map<number, HTMLElement>());
  // The full 24-hour grid is always drawn in both Day and Week views (#27121 follow-up): collapsing empty runs into
  // bands meant an empty day looked empty and, once a first item existed, creating the second needed another click on a
  // band. Bands remain in the plan/lib for the range tests and any future opt-in, but the axis never collapses here.
  const showAllHours = true;
  const plan = useMemo(() => planAxis(days, timed, now, { open, full, showAllHours }), [days, timed, now, open, full, showAllHours]);
  useLayoutEffect(() => {
    planRef.current = plan;
  });
  // Pointer-down-drag on empty axis space selects a 15-minute range (owner request 5). When the page provides the
  // popover create path, the selection opens the draft popover; otherwise it hands the slot straight to `onAdd`.
  const completeRange = useCallback(
    (slot: CalendarSlot, rect: DOMRect, col: HTMLElement) => {
      if (onCreateDraft && slot.at !== undefined && slot.endAt !== undefined) {
        setDraft({ day: slot.day, startAt: slot.at, endAt: slot.endAt, anchorRect: rect, col });
      } else {
        onAdd(slot);
      }
    },
    [onCreateDraft, onAdd],
  );
  const closeDraft = useCallback(() => {
    const day = draft?.day;
    setDraft(null);
    setDraftTitle("");
    setDraftNote("");
    if (day !== undefined) columnRefs.current.get(day)?.focus({ preventScroll: true });
  }, [draft]);
  // The popover asks for a fresh rect after the axis scrolls: the selection block moves with the grid.
  const draftAnchorRect = useCallback((): DOMRect => {
    if (!draft) return new DOMRect();
    return axisSelectionRect(draft.col, planRef.current, draft.day, draft.startAt, draft.endAt);
  }, [draft, planRef]);
  const { range, start: startRange } = useRangeSelect(completeRange, planRef);
  const openBand = useCallback((seg: Pick<AxisSegment, "from" | "to">) => setOpen((o) => new Set([...o, ...hoursOf(seg.from, seg.to)])), []);
  // Open where the day's to-dos and the moment are in sight; again whenever the days change, and once their to-dos come.
  const start = firstHour(days, timed, now);
  const shownTimed = timed.some((e) => days.some((d) => sameDay(e.start, d)));
  useLayoutEffect(() => {
    if (scroller.current) scroller.current.scrollTop = Math.max(0, axisY(plan, start * 60) - LABEL_ROOM);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [days[0], days.length, shownTimed]);
  // a dragged to-do held over a band opens it
  const dropDay = drag?.drop?.at !== undefined ? days.find((d) => sameDay(d, drag.drop!.day)) : undefined;
  const dropMinutes = dropDay !== undefined && drag?.drop?.at !== undefined ? minutesInto(drag.drop.at, dropDay) : undefined;
  const under = dropMinutes === undefined ? undefined : plan.segments.find((g) => g.band && dropMinutes >= g.from * 60 && dropMinutes < g.to * 60);
  const underKey = under ? `${under.from}-${under.to}` : "";
  useEffect(() => {
    if (!underKey) return;
    const [from, to] = underKey.split("-").map(Number);
    const timer = setTimeout(() => openBand({ from, to }), BAND_HOLD_MS);
    return () => clearTimeout(timer);
  }, [underKey, openBand]);
  const cols = { gridTemplateColumns: `${GUTTER}px repeat(${days.length}, minmax(0, 1fr))` };
  const nowY = plan.now;
  const hourName = (h: number) => clock(new Date(2023, 0, 1, h).getTime());
  const allDayLines = single ? ALL_DAY_LINES.day : ALL_DAY_LINES.week;

  return (
    <div className="flex h-full flex-col" data-testid="todo-calendar-axis">
      <div className="grid shrink-0 border-b border-line" style={cols}>
        <span />
        {days.map((d, i) => (
          <DayHead key={d} day={d} name={names[i]} now={now} weekend={isWeekend(d)} lunar={lunar} onPick={days.length > 1 ? () => onPickDay(d) : undefined} />
        ))}
      </div>
      {!timedOnly && (
        <div className={cx("grid shrink-0 border-b border-line-strong", allDayWhole && "max-h-[40vh] overflow-y-auto")} style={cols}>
          <span className="pt-1.5 pr-2 text-right text-submeta text-ink-3">{t("todos.calendar_all_day")}</span>
          {days.map((d) => {
            const target = drag?.drop && drag.drop.at === undefined && sameDay(drag.drop.day, d);
            const dayLabel = formatMonthDay(d);
            const allDay = entriesOn(d, entries).filter((e) => e.allDay);
            const fits = allDayWhole || allDay.length <= allDayLines;
            const shown = fits ? allDay : allDay.slice(0, allDayLines - 1);
            return (
              <div
                key={d}
                role="button"
                tabIndex={0}
                aria-label={t("todos.v2_calendar_add_all_day", { day: dayLabel })}
                data-testid="todo-calendar-all-day"
                data-drop="all-day"
                data-day={d}
                onClick={() => onAdd({ day: d })}
                onKeyDown={(ev) => {
                  if (ev.target !== ev.currentTarget || (ev.key !== "Enter" && ev.key !== " ")) return;
                  ev.preventDefault();
                  onAdd({ day: d });
                }}
                className={cx(
                  "min-h-7 min-w-0 cursor-cell gap-px border-l border-line p-1 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-accent",
                  single && wide ? "grid grid-cols-2 content-start gap-x-2" : "flex flex-col",
                  isWeekend(d) && "bg-inset",
                  target && "bg-accent/10",
                )}
              >
                {shown.map((e) => (
                  <EntryLine key={e.id} e={e} onOpen={onOpen} onTick={onTick} onDrag={onDrag} moving={drag?.entry.id === e.id} />
                ))}
                {!fits && (
                  <span className="flex h-5 items-center px-1">
                    <MorePill hidden={allDay.slice(shown.length)} onShow={() => setAllDayWhole(true)} />
                  </span>
                )}
                {target && <EntryLine e={drag.entry} onOpen={() => {}} ghost />}
              </div>
            );
          })}
        </div>
      )}
      <div ref={scroller} data-drop-scroll className="relative min-h-0 flex-1 overflow-y-auto">
        <div className="relative grid" style={{ ...cols, height: plan.height }}>
          <div className="relative">
            {plan.segments
              .filter((g) => g.top > 0 && (nowY === undefined || Math.abs(g.top - nowY) > NOW_ROOM))
              .map((g) => (
                <span
                  key={g.from}
                  data-testid="todo-calendar-hour-label"
                  data-hour={g.from}
                  className="pointer-events-none absolute right-2 -translate-y-1/2 text-submeta whitespace-nowrap text-ink-3 tabular-nums"
                  style={{ top: g.top }}
                >
                  {hourName(g.from)}
                </span>
              ))}
            {plan.segments
              .filter((g) => g.band)
              .map((g) => (
                <button
                  key={`band-${g.from}`}
                  type="button"
                  data-testid="todo-calendar-band"
                  data-from={g.from}
                  data-to={g.to}
                  aria-label={t("todos.calendar_show_hours", { from: hourName(g.from), to: hourName(g.to % 24) })}
                  title={t("todos.calendar_show_hours", { from: hourName(g.from), to: hourName(g.to % 24) })}
                  onClick={() => openBand(g)}
                  className="absolute inset-x-0 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-accent"
                  style={{ top: g.top + 1, height: g.height - 1 }}
                />
              ))}
            {nowY !== undefined && (
              <span data-testid="todo-calendar-now-time" className="absolute right-1 z-10 -translate-y-1/2 rounded-full bg-danger-fill px-1.5 text-submeta font-semibold whitespace-nowrap text-white tabular-nums" style={{ top: nowY }}>
                {clock(now)}
              </span>
            )}
          </div>
          {days.map((d, i) => {
            const dayLabel = formatMonthDay(d);
            const column = plan.columns[i];
            // Duration blocks are positioned by their real time range and side-by-side in lanes where they overlap.
            const placements = lanes(entriesOn(d, timed), 30);
            return (
              <div
                key={d}
                ref={(el) => {
                  if (el) columnRefs.current.set(d, el);
                  else columnRefs.current.delete(d);
                }}
                role="button"
                tabIndex={0}
                aria-label={t("todos.v2_calendar_add_on_day", { day: dayLabel })}
                data-testid="todo-calendar-column"
                data-drop="axis"
                data-day={d}
                className={cx("relative cursor-cell border-l border-line focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-accent", isWeekend(d) && "bg-inset")}
                onPointerDown={(ev) => startRange(d, ev)}
                onClick={(ev) => {
                  const box = ev.currentTarget.getBoundingClientRect();
                  const at = slotAt(d, axisMinutes(plan, ev.clientY - box.top));
                  if (onCreateDraft) {
                    const endAt = at + DEFAULT_BLOCK_MINUTES * 60_000;
                    setDraft({ day: d, startAt: at, endAt, anchorRect: axisSelectionRect(ev.currentTarget, plan, d, at, endAt), col: ev.currentTarget });
                  } else {
                    onAdd({ day: d, at });
                  }
                }}
                onKeyDown={(ev) => {
                  if (ev.target !== ev.currentTarget || (ev.key !== "Enter" && ev.key !== " ")) return;
                  ev.preventDefault();
                  const at = slotAt(d, MORNING * 60);
                  if (onCreateDraft) {
                    const endAt = at + DEFAULT_BLOCK_MINUTES * 60_000;
                    setDraft({ day: d, startAt: at, endAt, anchorRect: axisSelectionRect(ev.currentTarget, plan, d, at, endAt), col: ev.currentTarget });
                  } else {
                    onAdd({ day: d, at });
                  }
                }}
              >
                {plan.segments.map((g) => (
                  <div key={g.from} aria-hidden data-testid="todo-calendar-hour-line" className="pointer-events-none absolute inset-x-0 h-px bg-line" style={{ top: g.top }} />
                ))}
                {plan.segments
                  .filter((g) => g.band)
                  .map((g) => (
                    <div
                      key={`band-${g.from}`}
                      aria-hidden
                      onClick={(ev) => {
                        ev.stopPropagation();
                        openBand(g);
                      }}
                      className="absolute inset-x-0 cursor-pointer hover:bg-hover"
                      style={{ top: g.top + 1, height: g.height - 1, backgroundImage: BAND_LOOK }}
                    />
                  ))}
                {column.lines
                  .filter(({ entry: e }) => !e.end)
                  .map(({ entry: e, top }) => (
                    <AxisLine
                      key={e.id}
                      e={e}
                      time={single}
                      top={top}
                      height={AXIS.line}
                      onOpen={onOpen}
                      onTick={onTick}
                      onDrag={onDrag}
                      selected={e.todoId === selectedId}
                      moving={drag?.entry.id === e.id}
                    />
                  ))}
                {placements
                  .filter((p) => p.entry.end)
                  .map((p) => {
                    const e = p.entry;
                    const previewEnd = resizing?.entry.id === e.id ? resizing.endAt : e.end!;
                    const startMin = minutesInto(e.start, d);
                    const endMin = minutesInto(previewEnd, d);
                    const top = axisY(plan, startMin);
                    const bottom = axisY(plan, endMin);
                    const height = Math.max(MIN_BLOCK_HEIGHT, bottom - top);
                    return (
                      <AxisBlock
                        key={e.id}
                        e={{ ...e, end: previewEnd }}
                        top={top}
                        height={height}
                        left={`calc(2px + (100% - 4px) * ${p.lane / p.lanes})`}
                        width={`calc((100% - 4px) / ${p.lanes})`}
                        time={single}
                        selected={e.todoId === selectedId}
                        moving={drag?.entry.id === e.id || resizing?.entry.id === e.id}
                        onOpen={onOpen}
                        onTick={onTick}
                        onDrag={onDrag}
                        onResizeStart={onResizeStart}
                      />
                    );
                  })}
                {column.more.map((m) => (
                  <div key={`more-${m.hour}`} className="absolute flex items-center px-1.5" style={{ top: m.top, height: AXIS.line, left: 2, right: 2 }}>
                    <MorePill hidden={m.hidden} onShow={() => setFull((f) => new Set([...f, m.hour]))} />
                  </div>
                ))}
                {range && range.day === d && (
                  <div
                    data-testid="todo-calendar-range"
                    aria-hidden
                    className="pointer-events-none absolute z-20 rounded-[6px] bg-accent/20 ring-2 ring-accent"
                    style={{ top: axisY(plan, range.startMin), height: Math.max(MIN_BLOCK_HEIGHT, axisY(plan, range.endMin) - axisY(plan, range.startMin)), left: 2, right: 2 }}
                  />
                )}
                {draft && sameDay(draft.day, d) && (
                  <div
                    data-testid="todo-calendar-draft-block"
                    aria-hidden
                    className="pointer-events-none absolute z-20 rounded-[6px] bg-accent/20 ring-2 ring-accent"
                    style={{
                      top: axisY(plan, minutesInto(draft.startAt, d)),
                      height: Math.max(MIN_BLOCK_HEIGHT, axisY(plan, minutesInto(draft.endAt, d)) - axisY(plan, minutesInto(draft.startAt, d))),
                      left: 2,
                      right: 2,
                    }}
                  />
                )}
                {externalDrop && sameDay(externalDrop.day, d) && (
                  <DropBlock at={externalDrop.at} day={d} plan={plan} />
                )}
                {drag?.drop?.at !== undefined && sameDay(drag.drop.day, d) &&
                  (drag.entry.end ? (
                    <DropBlock at={drag.drop.at} day={d} plan={plan} durationMs={drag.entry.end - drag.entry.start} title={drag.entry.title} />
                  ) : (
                    <DropLine e={drag.entry} at={drag.drop.at} top={axisY(plan, minutesInto(drag.drop.at, d))} />
                  ))}
                {nowY !== undefined && (
                  <div
                    aria-hidden
                    data-testid={sameDay(d, now) ? "todo-calendar-now" : undefined}
                    className={cx("pointer-events-none absolute right-0 left-0 z-[1] -translate-y-1/2 bg-danger-fill", !sameDay(d, now) && "opacity-50")}
                    style={{ top: nowY, height: sameDay(d, now) ? 1.5 : 1 }}
                  >
                    {sameDay(d, now) && <span className="absolute -left-1 size-2 rounded-full bg-danger-fill" style={{ top: -3.25 }} />}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      </div>
      {draft && onCreateDraft && (
        <CalendarDraftPopover
          // Re-keyed per range so the time inputs reset to the new selection while the controlled title/note carry over.
          key={`${draft.day}-${draft.startAt}-${draft.endAt}`}
          anchorRect={draft.anchorRect}
          getAnchorRect={draftAnchorRect}
          day={draft.day}
          startAt={draft.startAt}
          endAt={draft.endAt}
          title={draftTitle}
          note={draftNote}
          onTitleChange={setDraftTitle}
          onNoteChange={setDraftNote}
          onSave={onCreateDraft}
          onClose={closeDraft}
        />
      )}
    </div>
  );
}

/** Where a dragged to-do would land on the axis (`top` px down it), and the time it would be due. */
function DropLine({ e, at, top }: { e: CalendarEntry; at: number; top: number }) {
  return (
    <div
      data-testid="todo-calendar-drop"
      aria-hidden
      className="pointer-events-none absolute z-10 flex items-center gap-1.5 rounded-chip bg-surface px-1.5 text-submeta shadow-card ring-2 ring-accent"
      style={{ top, height: AXIS.line, left: 2, right: 2 }}
    >
      <span className="min-w-0 truncate text-ink">{e.title}</span>
      <span className="flex-1" />
      <span data-testid="todo-calendar-drop-time" className="shrink-0 font-semibold text-accent-ink tabular-nums">
        {clock(at)}
      </span>
    </div>
  );
}

/** A duration block where a dragged block or a list item would land: its top at `at`, as tall as the carried duration
 * (or the default block length for a list item). */
function DropBlock({ at, day, plan, durationMs = DEFAULT_BLOCK_MINUTES * 60_000, title }: { at: number; day: number; plan: AxisPlan; durationMs?: number; title?: string }) {
  const top = axisY(plan, minutesInto(at, day));
  const bottom = axisY(plan, minutesInto(at + durationMs, day));
  return (
    <div
      data-testid="todo-calendar-drop"
      aria-hidden
      className="pointer-events-none absolute z-10 flex min-w-0 items-center gap-1 overflow-hidden rounded-[8px] bg-accent/20 px-1.5 text-submeta ring-2 ring-accent"
      style={{ top, height: Math.max(MIN_BLOCK_HEIGHT, bottom - top), left: 2, right: 2 }}
    >
      {title && <span className="min-w-0 truncate text-accent-ink">{title}</span>}
      <span className="flex-1" />
      <span data-testid="todo-calendar-drop-time" className="shrink-0 font-semibold text-accent-ink tabular-nums">
        {clock(at)}
      </span>
    </div>
  );
}

/** A to-do being dragged (#2045), and where it would land now (none: nowhere it can go). */
interface Dragging {
  entry: CalendarEntry;
  drop?: CalendarDrop;
}

/** A block being resized by its bottom edge, and the end moment the pointer holds. */
interface Resizing {
  entry: CalendarEntry;
  endAt: number;
}

/** Where entry would land with the pointer at x, y: on an axis column its top edge `grab` px above the pointer (it
 * stays where it was picked up), the time there as the axis is laid out (`minutesAt`); on a day's All day row all day;
 * on a day of the month at the same time. */
function dropAt(entry: CalendarEntry, x: number, y: number, grab: number, minutesAt: (y: number) => number): CalendarDrop | undefined {
  const el = document.elementFromPoint(x, y)?.closest<HTMLElement>("[data-drop]");
  const day = Number(el?.dataset.day);
  if (!el || !Number.isFinite(day)) return undefined;
  switch (el.dataset.drop) {
    case "axis":
      return dropOnAxis(day, minutesAt(y - grab - el.getBoundingClientRect().top));
    case "all-day":
      return dropOnDay(entry, day, true);
    case "month":
      return dropOnDay(entry, day);
  }
  return undefined;
}

/** The click a drag ends with (on the entry, or the axis under it) neither opens the to-do nor makes a new one. */
function swallowNextClick() {
  const stop = (e: MouseEvent) => {
    e.stopPropagation();
    e.preventDefault();
  };
  window.addEventListener("click", stop, { capture: true, once: true });
  setTimeout(() => window.removeEventListener("click", stop, { capture: true }), 0);
}

/** Dragging an entry to another time or day: a mouse once it moves a few px (a click still opens the to-do), a touch
 * once it is held still (a swipe still scrolls and turns pages). The axis scrolls when the pointer nears its edge;
 * Escape puts it back; letting go where it can land calls onDrop. */
function useDrag(root: RefObject<HTMLElement | null>, onDrop: (entry: CalendarEntry, drop: CalendarDrop) => void, plan: RefObject<AxisPlan | null>) {
  const [dragging, setDragging] = useState<Dragging | null>(null);
  const start = useCallback<DragStart>(
    (entry, ev) => {
      if (ev.button !== 0 || ev.ctrlKey || ev.metaKey || ev.shiftKey || ev.altKey) return;
      const el = ev.currentTarget;
      const id = ev.pointerId;
      const x0 = ev.clientX;
      const y0 = ev.clientY;
      const grab = y0 - el.getBoundingClientRect().top;
      const touch = ev.pointerType === "touch";
      let active = false;
      let cancelled = false;
      let current: Dragging | null = null;
      const show = (d: Dragging | null) => {
        current = d;
        setDragging(d);
      };
      const begin = () => {
        active = true;
        try {
          el.setPointerCapture(id);
        } catch {
          // the pointer is gone already: its up or cancel ends this
        }
        show({ entry });
      };
      const hold = touch ? setTimeout(begin, HOLD_MS) : undefined;
      const scroll = (y: number) => {
        const box = root.current?.querySelector<HTMLElement>("[data-drop-scroll]");
        if (!box) return;
        const r = box.getBoundingClientRect();
        if (y < r.top + EDGE) box.scrollTop -= EDGE / 2;
        else if (y > r.bottom - EDGE) box.scrollTop += EDGE / 2;
      };
      const move = (e: PointerEvent) => {
        if (e.pointerId !== id || cancelled) return;
        if (!active) {
          if (Math.hypot(e.clientX - x0, e.clientY - y0) <= MOVE_SLOP) return;
          if (touch) return end(); // moved before the hold: a swipe, the page's to scroll
          begin();
        }
        scroll(e.clientY);
        // back where it was picked up, it stays at its own time: on the axis a line stands in its hour's stack, not at
        // its minute (#27121), so the place under it may say another time
        const home = Math.hypot(e.clientX - x0, e.clientY - y0) <= MOVE_SLOP;
        show({ entry, drop: home ? { day: startOfDay(entry.start), at: entry.allDay ? undefined : entry.start } : dropAt(entry, e.clientX, e.clientY, grab, (at) => (plan.current ? axisMinutes(plan.current, at) : 0)) });
      };
      // once held, a touch moves the to-do, not the page
      const still = (e: TouchEvent) => {
        if (active) e.preventDefault();
      };
      const up = (e: PointerEvent) => {
        if (e.pointerId !== id) return;
        const drop = current?.drop;
        end();
        if (!active) return;
        swallowNextClick();
        if (!cancelled && drop) onDrop(entry, drop);
      };
      const lost = (e: PointerEvent) => {
        if (e.pointerId === id) end();
      };
      const key = (e: KeyboardEvent) => {
        if (e.key !== "Escape" || !active || cancelled) return;
        e.preventDefault();
        e.stopPropagation();
        cancelled = true;
        show(null);
      };
      const menu = (e: Event) => {
        if (active) e.preventDefault();
      };
      function end() {
        clearTimeout(hold);
        window.removeEventListener("pointermove", move);
        window.removeEventListener("pointerup", up);
        window.removeEventListener("pointercancel", lost);
        window.removeEventListener("keydown", key, true);
        window.removeEventListener("touchmove", still);
        window.removeEventListener("contextmenu", menu, true);
        if (current) show(null);
      }
      window.addEventListener("pointermove", move);
      window.addEventListener("pointerup", up);
      window.addEventListener("pointercancel", lost);
      window.addEventListener("keydown", key, true);
      window.addEventListener("touchmove", still, { passive: false });
      window.addEventListener("contextmenu", menu, true);
    },
    [root, onDrop, plan],
  );
  return { dragging, start };
}

/** Pointer-down-drag on empty axis space selects a range snapped to 15 minutes (owner request 5): a real drag calls
 * `onComplete` with the start/end slot and the selection block's viewport rect (for the create popover); a plain click is
 * left to the column's onClick, which adds one slot. A mouse activates past MOVE_SLOP; a touch only after HOLD_MS still,
 * so a swipe keeps scrolling the axis. */
function useRangeSelect(onComplete: (slot: CalendarSlot, rect: DOMRect, col: HTMLElement) => void, plan: RefObject<AxisPlan | null>) {
  const [range, setRange] = useState<RangeSelection | null>(null);
  const start = useCallback(
    (day: number, ev: ReactPointerEvent<HTMLElement>) => {
      if (ev.button !== 0 || ev.ctrlKey || ev.metaKey || ev.shiftKey || ev.altKey) return;
      // an entry (line or block), its tick or a resize handle owns this gesture
      if ((ev.target as HTMLElement).closest("button,[data-resize-handle],[data-testid='todo-calendar-block']")) return;
      const col = ev.currentTarget;
      const id = ev.pointerId;
      const x0 = ev.clientX;
      const y0 = ev.clientY;
      const touch = ev.pointerType === "touch";
      const minutesAt = (clientY: number) => (plan.current ? axisMinutes(plan.current, clientY - col.getBoundingClientRect().top) : 0);
      let active = false;
      let startMin = minutesAt(y0);
      const begin = () => {
        active = true;
        const r = rangeOnAxis(day, startMin, startMin + DROP_SNAP);
        setRange({ day, startMin: minutesInto(r.startAt, day), endMin: minutesInto(r.endAt, day) });
      };
      const hold = touch ? setTimeout(begin, HOLD_MS) : undefined;
      const move = (e: PointerEvent) => {
        if (e.pointerId !== id) return;
        if (!active) {
          if (Math.hypot(e.clientX - x0, e.clientY - y0) <= MOVE_SLOP) return;
          if (touch) return end(); // moved before the hold: a swipe, the scroller's to take
          begin();
        }
        if (touch) e.preventDefault();
        const r = rangeOnAxis(day, startMin, minutesAt(e.clientY));
        setRange({ day, startMin: minutesInto(r.startAt, day), endMin: minutesInto(r.endAt, day) });
      };
      // once held, a touch move selects, not scrolls
      const still = (e: TouchEvent) => {
        if (active) e.preventDefault();
      };
      const up = (e: PointerEvent) => {
        if (e.pointerId !== id) return;
        const wasActive = active;
        const endClientY = e.clientY;
        end();
        if (!wasActive) return;
        swallowNextClick();
        const r = rangeOnAxis(day, startMin, minutesAt(endClientY));
        const slot: CalendarSlot = { day, at: r.startAt, endAt: r.endAt };
        onComplete(slot, axisSelectionRect(col, plan.current, day, r.startAt, r.endAt), col);
      };
      const lost = (e: PointerEvent) => {
        if (e.pointerId === id) end();
      };
      const key = (e: KeyboardEvent) => {
        if (e.key !== "Escape" || !active) return;
        e.preventDefault();
        end();
      };
      function end() {
        clearTimeout(hold);
        window.removeEventListener("pointermove", move);
        window.removeEventListener("pointerup", up);
        window.removeEventListener("pointercancel", lost);
        window.removeEventListener("keydown", key, true);
        window.removeEventListener("touchmove", still);
        setRange(null);
      }
      window.addEventListener("pointermove", move);
      window.addEventListener("pointerup", up);
      window.addEventListener("pointercancel", lost);
      window.addEventListener("keydown", key, true);
      window.addEventListener("touchmove", still, { passive: false });
    },
    [onComplete, plan],
  );
  return { range, start };
}

/** A block's bottom edge dragged to a new end: the preview follows the pointer (snapped to 15 minutes, at least one slot
 * long), and letting go calls onResize with the end moment. Escape cancels. */
function useResize(onResize: (entry: CalendarEntry, endAt: number) => void, plan: RefObject<AxisPlan | null>) {
  const [resizing, setResizing] = useState<Resizing | null>(null);
  const start = useCallback<ResizeStart>(
    (entry, ev) => {
      if (ev.button !== 0 || ev.ctrlKey || ev.metaKey || ev.shiftKey || ev.altKey) return;
      const handle = ev.currentTarget;
      const id = ev.pointerId;
      const day = startOfDay(entry.start);
      const column = handle.closest<HTMLElement>("[data-drop='axis']");
      if (!column || !plan.current) return;
      const minEnd = entry.start + DROP_SNAP * 60_000;
      const endAtFor = (clientY: number) => {
        const mins = axisMinutes(plan.current!, clientY - column.getBoundingClientRect().top);
        const snapped = Math.min(24 * 60, Math.max(0, Math.round(mins / DROP_SNAP) * DROP_SNAP));
        const d = new Date(day);
        const at = new Date(d.getFullYear(), d.getMonth(), d.getDate(), Math.floor(snapped / 60), snapped % 60).getTime();
        return Math.max(at, minEnd);
      };
      let current: number | null = null;
      let cancelled = false;
      const move = (e: PointerEvent) => {
        if (e.pointerId !== id || cancelled) return;
        current = endAtFor(e.clientY);
        setResizing({ entry, endAt: current });
      };
      const up = (e: PointerEvent) => {
        if (e.pointerId !== id) return;
        const endAt = current ?? endAtFor(e.clientY);
        end();
        if (cancelled) return;
        swallowNextClick();
        onResize(entry, endAt);
      };
      const lost = (e: PointerEvent) => {
        if (e.pointerId === id) end();
      };
      const key = (e: KeyboardEvent) => {
        if (e.key !== "Escape") return;
        e.preventDefault();
        cancelled = true;
        end();
      };
      function end() {
        window.removeEventListener("pointermove", move);
        window.removeEventListener("pointerup", up);
        window.removeEventListener("pointercancel", lost);
        window.removeEventListener("keydown", key, true);
        setResizing(null);
      }
      window.addEventListener("pointermove", move);
      window.addEventListener("pointerup", up);
      window.addEventListener("pointercancel", lost);
      window.addEventListener("keydown", key, true);
    },
    [onResize, plan],
  );
  return { resizing, start };
}

export function TodoCalendar({
  todos,
  lookup,
  mode,
  anchor,
  showDone,
  todosV2,
  selectedId,
  timedOnly,
  axisPlanRef,
  externalDrop,
  onMode,
  onAnchor,
  onShowDone,
  onOpen,
  onAdd,
  onCreateDraft,
  onShowList,
  onMove,
  onToggleDone,
}: {
  todos: readonly Todo[];
  lookup: SessionLookup;
  mode: CalendarMode;
  anchor: number;
  showDone: boolean;
  todosV2?: boolean;
  selectedId?: string;
  /** Day split: draw only timed to-dos on the axis; date-only and undated ones live in the list above it. */
  timedOnly?: boolean;
  /** Receives the axis layout so a list-to-axis drag can map its pointer to a time. */
  axisPlanRef?: MutableRefObject<AxisPlan | null>;
  /** A list-to-axis drag's current landing spot. */
  externalDrop?: ExternalDrop | null;
  onMode: (mode: CalendarMode, day?: number) => void;
  onAnchor: (day: number) => void;
  onShowDone: (on: boolean) => void;
  onOpen: (id: string) => void;
  onAdd: (slot: CalendarSlot) => void;
  /** Creates a to-do from the light draft popover (title, note, start/end). When absent, axis clicks/drags call
   * `onAdd` directly, preserving the simpler shared-calendar behavior. */
  onCreateDraft?: (input: CalendarDraftInput) => void | boolean | Promise<void | boolean>;
  onShowList: () => void;
  /** Saves a to-do dragged to another time or day (#2045); resolves once saved, or failed (said by the page). Without
   * it nothing is dragged. */
  onMove?: (id: string, patch: DuePatch) => Promise<unknown>;
  /** The list's completion (#18857): marks a to-do done (`done` true) or open again, with Undo in its toast. Without it
   * the ticks are only drawn. */
  onToggleDone?: (todo: Todo, done: boolean) => void;
}) {
  const phone = useMedia(PHONE);
  const now = useNow(60_000);
  const first = useMemo(() => weekStartDay(), []);
  const weekend = useMemo(() => weekendDays(), []);
  const [monthStyle, setMonthStyle] = useTodoPreference(MONTH_STYLE_KEY, readStyle);
  const [lunarPref, setLunarPref] = useTodoPreference(LUNAR_KEY, readLunar);
  // The Chinese calendar's days are offered in Simplified Chinese only, as on iOS.
  const lunarOffered = currentLanguage() === "zh-Hans";
  const lunar = lunarOffered && lunarPref === "1";
  // A phone's width has no room for seven columns: its week is the day.
  const shown: CalendarMode = phone && mode === "week" ? "day" : mode;
  const [from, to] = calendarRange(shown, anchor, first);
  // A to-do dropped somewhere is drawn there at once, and back where it was if saving it fails.
  const [moves, setMoves] = useState<Record<string, DuePatch>>({});
  const shownTodos = useMemo(() => (Object.keys(moves).length ? todos.map((td) => (moves[td.id] ? movedTodo(td, moves[td.id]) : td)) : todos), [todos, moves]);
  const entries = useMemo(
    () => calendarEntries(shownTodos, { lookup, showDone, from, to, now, repoGateLook: todosV2 ? repoGatePRLook : undefined }),
    [shownTodos, lookup, showDone, from, to, now, todosV2],
  );
  const download = () => {
    const hub = getState().mesh.find(h => h.self)?.hub_id || here();
    downloadDeadlines(entries, from, hub);
  };
  const drop = useCallback(
    async (entry: CalendarEntry, at: CalendarDrop) => {
      const patch = dropPatch(entry, at);
      if (!patch || !onMove) return;
      setMoves((m) => ({ ...m, [entry.todoId]: patch }));
      try {
        await onMove(entry.todoId, patch);
      } finally {
        setMoves(({ [entry.todoId]: _done, ...rest }) => rest);
      }
    },
    [onMove],
  );
  const resize = useCallback(
    async (entry: CalendarEntry, endAt: number) => {
      const patch = resizePatch(entry, endAt);
      if (!patch || !onMove) return;
      setMoves((m) => ({ ...m, [entry.todoId]: patch }));
      try {
        await onMove(entry.todoId, patch);
      } finally {
        setMoves(({ [entry.todoId]: _done, ...rest }) => rest);
      }
    },
    [onMove],
  );
  const tick = useMemo<TickEntry | undefined>(
    () =>
      onToggleDone &&
      ((e) => {
        const todo = todos.find((td) => td.id === e.todoId && td.manager === e.manager) ?? todos.find((td) => td.id === e.todoId);
        if (todo) onToggleDone(todo, !e.done);
      }),
    [todos, onToggleDone],
  );
  const root = useRef<HTMLDivElement>(null);
  const ownPlan = useRef<AxisPlan | null>(null);
  const plan = axisPlanRef ?? ownPlan;
  const { dragging, start: startDrag } = useDrag(root, drop, plan);
  const { resizing, start: startResize } = useResize(resize, plan);
  const onDrag = onMove ? startDrag : undefined;
  const onResizeStart = onMove ? startResize : undefined;
  const undated = useMemo(() => undatedCount(todos, now), [todos, now]);
  const step = useCallback((n: number) => onAnchor(stepAnchor(anchor, shown, n)), [anchor, shown, onAnchor]);
  const menu = useMenu();
  const [fold, setFold] = useState<Fold | null>(null);
  const folded = fold ? fold.ids.flatMap((id) => entries.filter((e) => e.id === id)) : [];
  // the page turned, or the last of them went (ticked while Show done is off): nothing left to list
  useEffect(() => {
    if (fold && (!fold.anchor.isConnected || !folded.length)) setFold(null);
  }, [fold, folded.length]);

  // ← → turn the page and T comes back to today, while nothing is being typed.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null;
      if (e.metaKey || e.ctrlKey || e.altKey || (el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT)$/.test(el.tagName) || el.closest?.("[data-calendar-popover], [role=menu]")))) return;
      if (e.key === "ArrowLeft") step(-1);
      else if (e.key === "ArrowRight") step(1);
      else if (e.key === "t" || e.key === "T") onAnchor(startOfDay(Date.now()));
      else return;
      e.preventDefault();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [step, onAnchor]);

  const modes: CalendarMode[] = phone ? ["day", "month", "year"] : ["day", "week", "month", "year"];
  const modeName: Record<CalendarMode, string> = { day: t("todos.calendar_day"), week: t("todos.calendar_week"), month: t("todos.calendar_month"), year: t("todos.calendar_year") };
  const heading = calendarHeading(shown, anchor);
  const axisDays = useMemo(() => (shown === "day" ? [startOfDay(anchor)] : calendarDays("week", anchor, first)), [shown, anchor, first]);
  const styleName: Record<MonthStyle, string> = { stacked: t("todos.calendar_style_stacked"), compact: t("todos.calendar_style_compact") };
  const items: MenuItem[] = [
    {
      key: "style",
      label: t("todos.calendar_month_style"),
      hint: styleName[monthStyle],
      onSelect: () => {},
      children: (["stacked", "compact"] as const).map((v) => ({ key: v, label: styleName[v], radio: true, checked: monthStyle === v, onSelect: () => setMonthStyle(v) })),
    },
    { key: "done", label: t("todos.calendar_show_done"), checked: showDone, onSelect: () => onShowDone(!showDone) },
    ...(lunarOffered ? [{ key: "lunar", label: t("todos.calendar_lunar"), checked: lunar, onSelect: () => setLunarPref(lunar ? "0" : "1") }] : []),
    { key: "ics", label: t("todos.calendar_download"), hint: ".ics", disabled: !entries.length, divider: true, onSelect: download },
  ];

  return (
    <div ref={root} className={cx("flex min-h-0 flex-1 flex-col", dragging && "cursor-grabbing select-none")} data-testid="todo-calendar" data-mode={shown} data-dragging={dragging ? "" : undefined}>
      <div className="flex shrink-0 flex-wrap items-center gap-2 px-3 py-3 sm:px-6">
        <h2 data-testid="todo-calendar-title" className="mr-auto min-w-0 truncate pl-1 text-xl text-ink">
          {heading.month && <span className="font-bold">{heading.month}</span>}
          {heading.month && " "}
          <span className={heading.month ? "text-ink-3" : "font-bold"}>{heading.year}</span>
        </h2>
        <div className="flex items-center gap-2">
          <Segmented label={t("todos.calendar_mode")} value={shown} options={modes.map((v) => ({ v, label: modeName[v] }))} onChange={(v) => onMode(v)} compact />
          <div className="flex h-8 shrink-0 items-center rounded-control bg-surface shadow-btn">
            <button type="button" onClick={() => step(-1)} aria-label={t("todos.calendar_previous")} title={t("todos.calendar_previous")} className="touch-hit flex h-full items-center px-2 text-ink-2 hover:text-ink">
              <Icon name="chevronLeft" size={14} />
            </button>
            <button type="button" data-testid="todo-calendar-today" onClick={() => onAnchor(startOfDay(Date.now()))} className="h-full px-1 text-tree-row font-medium text-ink">
              {t("todos.calendar_today")}
            </button>
            <button type="button" onClick={() => step(1)} aria-label={t("todos.calendar_next")} title={t("todos.calendar_next")} className="touch-hit flex h-full items-center px-2 text-ink-2 hover:text-ink">
              <Icon name="chevronRight" size={14} />
            </button>
          </div>
          <button
            type="button"
            data-testid="todo-calendar-menu"
            aria-label={t("todos.calendar_options")}
            title={t("todos.calendar_options")}
            aria-haspopup="menu"
            aria-expanded={Boolean(menu.anchor)}
            onClick={menu.open}
            className={cx("touch-hit flex size-8 shrink-0 items-center justify-center rounded-control hover:bg-hover hover:text-ink", menu.anchor ? "bg-hover text-ink" : "text-ink-2")}
          >
            <Icon name="more" size={16} />
          </button>
          {menu.anchor && <Menu items={items} anchor={menu.anchor} onClose={menu.close} align="right" width={240} />}
        </div>
      </div>
      <div className="mx-3 min-h-0 flex-1 overflow-hidden rounded-card bg-surface shadow-card sm:mx-6">
        {shown === "year" ? (
          <Year anchor={anchor} first={first} weekend={weekend} entries={entries} now={now} onPickMonth={(d) => onMode("month", d)} />
        ) : shown === "month" ? (
          <Month
            anchor={anchor}
            first={first}
            weekend={weekend}
            entries={entries}
            now={now}
            style={monthStyle}
            narrow={phone}
            lunar={lunar}
            onOpen={onOpen}
            onTick={tick}
            onPickDay={(d) => onMode("day", d)}
            onShowDay={setFold}
            drag={dragging}
            onDrag={onDrag}
          />
        ) : (
          <Axis
            key={`${shown}:${axisDays[0]}`}
            days={axisDays}
            entries={entries}
            now={now}
            weekend={weekend}
            lunar={lunar}
            wide={!phone}
            selectedId={selectedId}
            timedOnly={timedOnly}
            externalDrop={externalDrop}
            resizing={resizing}
            onOpen={onOpen}
            onTick={tick}
            onAdd={onAdd}
            onCreateDraft={onCreateDraft}
            onPickDay={(d) => onMode("day", d)}
            drag={dragging}
            onDrag={onDrag}
            onResizeStart={onResizeStart}
            planRef={plan}
          />
        )}
      </div>
      {!timedOnly && (
        <div className="flex h-11 shrink-0 items-center gap-1.5 px-4 text-label text-ink-3 sm:px-7">
          {undated > 0 && (
            <>
              <span>{t("todos.calendar_undated", { count: undated })}</span>
              <span aria-hidden>·</span>
              <button type="button" data-testid="todo-calendar-undated" onClick={onShowList} className="text-accent-ink hover:underline">
                {t("todos.calendar_see_list")}
              </button>
            </>
          )}
        </div>
      )}
      {fold && folded.length > 0 && (
        <FoldPopover anchor={fold.anchor} title={fold.title} entries={folded} onOpen={onOpen} onTick={tick} onOpenDay={() => onMode("day", fold.day)} onClose={() => setFold(null)} />
      )}
    </div>
  );
}
