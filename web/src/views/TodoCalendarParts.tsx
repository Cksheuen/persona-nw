// The pieces the to-dos' calendar (TodoCalendar.tsx) draws a to-do with, as the iPhone's after Apple's Calendar
// (#18857, docs/assistant/todos.md "Calendar"): its tick, its one line in a day of the month or the All day row, its line
// on the time axis, "N more to-dos" where they don't all fit (#27121), and the popover that lists a day of the month.
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from "react";
import { createPortal } from "react-dom";
import { formatDate, t } from "../i18n";
import type { CalendarEntry } from "../lib/todo-calendar";
import { TODO_STATUS_INFO } from "../lib/todos";
import { Button, cx } from "../ui/atoms";
import { Icon } from "../ui/icons";
import { placeMenu, useEscapeClose } from "../ui/overlay";
import { inputClass } from "./assistant/parts";

/** Picks up an entry to drag it (TodoCalendar's useDrag). */
export type DragStart = (e: CalendarEntry, ev: ReactPointerEvent<HTMLElement>) => void;
/** Picks up a block's bottom edge to resize its end (TodoCalendar's useResize). */
export type ResizeStart = (e: CalendarEntry, ev: ReactPointerEvent<HTMLElement>) => void;
/** Marks an entry's to-do done, or open again once done (the list's own completion, with Undo in its toast). */
export type TickEntry = (e: CalendarEntry) => void;

/** A time of day in the page's language: "18:00", "6:00 PM". */
export const clock = (ms: number) => formatDate(ms, { hour: "numeric", minute: "2-digit" });

export function formatMonthDay(ms: number): string {
  return formatDate(ms, { month: "short", day: "numeric" });
}

/** An entry's dot (the month's Compact style): its state's color, red once overdue (before the state). */
export function dotColor(e: CalendarEntry): string {
  if (e.overdue) return "bg-red";
  switch (e.tone ?? TODO_STATUS_INFO[e.status].tone) {
    case "red":
      return "bg-red";
    case "green":
      return "bg-green";
    case "amber":
      return "bg-orange";
    case "attention":
      return "bg-status-needs";
    default:
      return "bg-ink-3";
  }
}

function timeText(e: CalendarEntry): string {
  const at = clock(e.start);
  return e.overdue ? t("todos.calendar_was_due", { when: at }) : at;
}

/** What a screen reader says for an entry: its title, its state and when (a block names its whole range). */
export function spoken(e: CalendarEntry): string {
  if (e.end && !e.allDay) return [e.title, e.statusLabel, `${timeText(e)}–${clock(e.end)}`].join(", ");
  return [e.title, e.statusLabel, e.allDay ? t("todos.calendar_all_day") : timeText(e)].join(", ");
}

/** The tick ring: open (red once overdue), or filled with a check once done. With onTick it is the to-do's checkbox,
 * read as the list's ("<title>", done or not); without it (a ghost being dragged) only drawn. */
export function Tick({ e, onTick }: { e: CalendarEntry; onTick?: TickEntry }) {
  const ring = (
    <span
      aria-hidden
      className={cx(
        "flex size-3 shrink-0 items-center justify-center rounded-full border-[1.5px] transition-colors",
        e.done ? "border-ink-3 bg-ink-3 text-surface" : e.overdue ? "border-red" : "border-ink-3",
        !onTick && !e.done && "text-transparent",
      )}
    >
      <Icon name="check" size={8} stroke={3} />
    </span>
  );
  if (!onTick) return ring;
  return (
    <button
      type="button"
      role="checkbox"
      aria-checked={e.done}
      aria-label={e.title}
      title={e.done ? t("todos.reopen_todo") : t("todos.complete_todo")}
      data-testid="todo-calendar-tick"
      data-todo-id={e.todoId}
      onPointerDown={(ev) => ev.stopPropagation()}
      onClick={(ev) => {
        ev.stopPropagation();
        onTick(e);
      }}
      // a few px round the ring take the click too; open, the ring shows its check under the pointer
      className={cx("touch-hit -m-1 flex shrink-0 items-center justify-center p-1", !e.done && "text-transparent hover:text-accent-ink")}
    >
      {ring}
    </button>
  );
}

/** A to-do as one line in a day of the month or the All day row: its tick, its title (red once overdue), its flag, and
 * in the month its time at the end. A ghost is where a dragged one would land. */
export function EntryLine({
  e,
  onOpen,
  onTick,
  time,
  onDrag,
  moving,
  ghost,
}: {
  e: CalendarEntry;
  onOpen: (id: string) => void;
  onTick?: TickEntry;
  time?: boolean;
  onDrag?: DragStart;
  moving?: boolean;
  ghost?: boolean;
}) {
  return (
    <div
      aria-hidden={ghost || undefined}
      className={cx(
        "flex h-5 min-w-0 shrink-0 items-center gap-1.5 rounded-chip px-1 hover:bg-hover",
        e.done && "opacity-50",
        moving && "opacity-30",
        ghost && "pointer-events-none bg-surface shadow-card ring-2 ring-accent",
      )}
    >
      <Tick e={e} onTick={ghost ? undefined : onTick} />
      <button
        type="button"
        data-testid={ghost ? "todo-calendar-drop" : "todo-calendar-entry"}
        data-todo-id={e.todoId}
        aria-label={spoken(e)}
        tabIndex={ghost ? -1 : undefined}
        onPointerDown={onDrag && ((ev) => onDrag(e, ev))}
        onClick={(ev) => {
          ev.stopPropagation();
          onOpen(e.todoId);
        }}
        className="flex h-full min-w-0 flex-1 items-center gap-1 text-left text-submeta select-none [-webkit-touch-callout:none]"
      >
        <span className={cx("min-w-0 truncate", e.overdue ? "text-red" : "text-ink", e.done && "line-through")}>{e.title}</span>
        <Marks e={e} />
        <span className="flex-1" />
        {time && !e.allDay && <span className="shrink-0 text-ink-3 tabular-nums">{clock(e.start)}</span>}
      </button>
    </div>
  );
}

/** A to-do's flag (high priority) and bell (a reminder still to be pushed), as on the list's row. */
function Marks({ e, size = 10 }: { e: CalendarEntry; size?: number }) {
  return (
    <>
      {e.high && <Icon name="flag" size={size} className="shrink-0 text-orange" />}
      {e.reminding && <Icon name="bell" size={size} className="shrink-0 text-ink-3" />}
    </>
  );
}

/** A to-do's line on the time axis (#27121): one line for each, in its hour, with the tick, the title with its flag and
 * bell, and on the day (`time`) its time at the end, "Overdue 11:30" in red once overdue; the week's columns are too
 * narrow for it, the red tick still says overdue. Dragged, it moves its to-do. */
export function AxisLine({
  e,
  time,
  onOpen,
  onTick,
  onDrag,
  selected,
  moving,
  top,
  height,
}: {
  e: CalendarEntry;
  time: boolean;
  onOpen: (id: string) => void;
  onTick?: TickEntry;
  onDrag?: DragStart;
  selected: boolean;
  moving?: boolean;
  /** Where it sits on its day's column, in px. */
  top: number;
  height: number;
}) {
  return (
    <div
      className={cx("absolute flex min-w-0 items-center gap-1.5 rounded-chip bg-field px-1.5 hover:bg-hover", e.done && "opacity-50", selected && "ring-2 ring-accent", moving && "opacity-30")}
      style={{ top, height, left: 2, right: 2 }}
    >
      <Tick e={e} onTick={onTick} />
      <button
        type="button"
        data-testid="todo-calendar-entry"
        data-todo-id={e.todoId}
        aria-label={spoken(e)}
        onPointerDown={onDrag && ((ev) => onDrag(e, ev))}
        onClick={(ev) => {
          ev.stopPropagation();
          onOpen(e.todoId);
        }}
        className="flex h-full min-w-0 flex-1 items-center gap-1 text-left text-submeta select-none [-webkit-touch-callout:none]"
      >
        <span className={cx("min-w-0 truncate text-ink", e.done && "line-through")}>{e.title}</span>
        <Marks e={e} />
        <span className="flex-1" />
        {time && (
          <span data-testid="todo-calendar-entry-time" className={cx("shrink-0 tabular-nums", e.overdue ? "text-red" : "text-ink-3")}>
            {e.overdue ? t("todos.calendar_overdue_at", { time: clock(e.start) }) : clock(e.start)}
          </span>
        )}
      </button>
    </div>
  );
}

/** A timed to-do with an end: a duration block on the axis (owner calendar request 5), like the system calendar's event.
 * Its whole body picks the block up to move it; the bottom edge is a resize handle that changes only the end. The block's
 * position and size are time-proportional (with a minimum height), `left`/`width` place overlapping blocks in lanes. */
export function AxisBlock({
  e,
  top,
  height,
  left,
  width,
  time,
  selected,
  moving,
  onOpen,
  onTick,
  onDrag,
  onResizeStart,
}: {
  e: CalendarEntry;
  top: number;
  height: number;
  left: string;
  width: string;
  time: boolean;
  selected: boolean;
  moving?: boolean;
  onOpen: (id: string) => void;
  onTick?: TickEntry;
  onDrag?: DragStart;
  onResizeStart?: ResizeStart;
}) {
  const range = e.end ? `${clock(e.start)}–${clock(e.end)}` : clock(e.start);
  const tall = height >= 38;
  return (
    <div
      data-testid="todo-calendar-block"
      data-todo-id={e.todoId}
      onPointerDown={onDrag && ((ev) => onDrag(e, ev))}
      className={cx(
        "group absolute flex min-w-0 select-none flex-col overflow-hidden rounded-[8px] px-1 py-0.5 ring-1 [-webkit-touch-callout:none]",
        e.done ? "bg-accent/10 ring-accent/20 opacity-50" : e.overdue ? "bg-red/12 ring-red/30" : "bg-accent/15 ring-accent/30 hover:bg-accent/20",
        selected && "ring-2 ring-accent",
        moving && "opacity-30",
      )}
      style={{ top, height, left, width }}
    >
      <div className="flex min-w-0 items-center gap-1">
        <Tick e={e} onTick={onTick} />
        <button
          type="button"
          data-testid="todo-calendar-entry"
          data-todo-id={e.todoId}
          aria-label={spoken(e)}
          onClick={(ev) => {
            ev.stopPropagation();
            onOpen(e.todoId);
          }}
          className="flex min-w-0 flex-1 items-center gap-1 text-left text-submeta"
        >
          <span className={cx("min-w-0 truncate font-medium text-accent-ink", e.done && "line-through")}>{e.title}</span>
          <Marks e={e} size={10} />
        </button>
        {time && !tall && <span className={cx("shrink-0 text-[10px] tabular-nums", e.overdue ? "text-red" : "text-accent-ink/80")}>{clock(e.start)}</span>}
      </div>
      {time && tall && (
        <span data-testid="todo-calendar-block-time" className={cx("truncate pl-5 text-[10px] tabular-nums", e.overdue ? "text-red" : "text-accent-ink/80")}>
          {e.overdue ? t("todos.calendar_overdue_at", { time: range }) : range}
        </span>
      )}
      {onResizeStart && e.end && (
        <div
          role="separator"
          aria-orientation="horizontal"
          aria-label={t("todos.calendar_resize_end")}
          title={t("todos.calendar_resize_end")}
          data-resize-handle=""
          onPointerDown={(ev) => {
            ev.stopPropagation();
            onResizeStart(e, ev);
          }}
          className="absolute inset-x-0 bottom-0 flex h-2.5 cursor-ns-resize items-end justify-center touch-none"
        >
          <span className="mb-0.5 h-0.5 w-6 rounded-full bg-current opacity-0 transition-opacity group-hover:opacity-40" />
        </div>
      )}
    </div>
  );
}

/** "N more to-dos" (#27121), the one way the calendar says some don't fit: the accent's (red while an overdue one is
 * among them), a button that shows them; "+N" where there is no room for words (a phone's month). */
export function MorePill({ hidden, narrow, onShow }: { hidden: readonly CalendarEntry[]; narrow?: boolean; onShow: (anchor: HTMLElement) => void }) {
  const late = hidden.some((e) => e.overdue && !e.done);
  const label = t("todos.calendar_more", { count: hidden.length });
  return (
    <button
      type="button"
      data-testid="todo-calendar-more"
      data-late={late || undefined}
      aria-label={label}
      title={narrow ? label : undefined}
      onPointerDown={(ev) => ev.stopPropagation()}
      onClick={(ev) => {
        ev.stopPropagation();
        onShow(ev.currentTarget);
      }}
      className={cx(
        "inline-flex h-[18px] max-w-full shrink-0 items-center gap-0.5 self-start rounded-full text-submeta font-medium whitespace-nowrap",
        narrow ? "px-1.5" : "pr-1.5 pl-2",
        late ? "bg-red/12 text-red hover:bg-red/20" : "bg-accent/12 text-accent-ink hover:bg-accent/20",
      )}
    >
      <span className="min-w-0 truncate">{narrow ? `+${hidden.length}` : label}</span>
      {!narrow && <Icon name="chevron" size={10} stroke={2.4} />}
    </button>
  );
}

/** The width of the popover that lists a day's to-dos, in px. */
const FOLD_W = 264;

/** A day of the month's to-dos, from its "N more to-dos" (#27121), listed over the page under it: each with its tick, a
 * click opens it; "Open this day" at its foot opens the day. A press elsewhere, Escape or a scroll puts it away; the
 * focus goes back to what opened it. */
export function FoldPopover({
  anchor,
  title,
  entries,
  onOpen,
  onTick,
  onOpenDay,
  onClose,
}: {
  anchor: HTMLElement;
  title: string;
  entries: CalendarEntry[];
  onOpen: (id: string) => void;
  onTick?: TickEntry;
  onOpenDay?: () => void;
  onClose: () => void;
}) {
  const box = useRef<HTMLDivElement>(null);
  const [place, setPlace] = useState<{ left: number; top: number } | null>(null);
  const close = useRef(onClose);
  useLayoutEffect(() => {
    close.current = onClose;
  });
  useEscapeClose(true, onClose);
  useLayoutEffect(() => {
    if (!box.current) return;
    const { left, top } = placeMenu(anchor.getBoundingClientRect(), box.current.offsetHeight, { width: FOLD_W, align: "left", side: "bottom", screenW: innerWidth, screenH: innerHeight, gap: 4 });
    setPlace({ left, top });
  }, [anchor, entries.length]);
  useEffect(() => {
    const down = (e: PointerEvent) => {
      const at = e.target as Node;
      if (!box.current?.contains(at) && !anchor.contains(at)) close.current();
    };
    // the axis scrolling under it would leave it behind
    const away = (e: Event) => {
      if (!box.current?.contains(e.target as Node)) close.current();
    };
    addEventListener("pointerdown", down, true);
    addEventListener("scroll", away, true);
    box.current?.querySelector<HTMLElement>('[data-testid="todo-calendar-entry"]')?.focus({ preventScroll: true });
    const el = box.current;
    return () => {
      removeEventListener("pointerdown", down, true);
      removeEventListener("scroll", away, true);
      const active = document.activeElement;
      if (anchor.isConnected && (!active || active === document.body || el?.contains(active))) anchor.focus({ preventScroll: true });
    };
  }, [anchor]);
  return createPortal(
    <div
      ref={box}
      role="dialog"
      aria-label={title}
      data-calendar-popover=""
      data-testid="todo-calendar-fold-list"
      className="fixed z-50 rounded-card bg-surface p-1 shadow-overlay"
      style={{ left: place?.left ?? -9999, top: place?.top ?? -9999, width: FOLD_W }}
    >
      <div className="px-2 pt-1 pb-0.5 text-submeta text-ink-3">{title}</div>
      {entries.map((e) => (
        <div key={e.id} className={cx("flex h-8 min-w-0 items-center gap-2 rounded-[10px] px-2 hover:bg-hover", e.done && "opacity-50")}>
          <Tick e={e} onTick={onTick} />
          <button
            type="button"
            data-testid="todo-calendar-entry"
            data-todo-id={e.todoId}
            aria-label={spoken(e)}
            onClick={() => {
              onClose();
              onOpen(e.todoId);
            }}
            className="flex h-full min-w-0 flex-1 items-center gap-1.5 text-left text-label"
          >
            <span className={cx("min-w-0 truncate", e.overdue ? "text-red" : "text-ink", e.done && "line-through")}>{e.title}</span>
            <Marks e={e} size={11} />
            <span className="flex-1" />
            <span className={cx("shrink-0 tabular-nums", e.overdue ? "text-red" : "text-ink-3")}>{e.allDay ? t("todos.calendar_all_day") : clock(e.start)}</span>
          </button>
        </div>
      ))}
      {onOpenDay && (
        <div className="mt-0.5 flex justify-end border-t border-line px-1 pt-1">
          <button
            type="button"
            data-testid="todo-calendar-open-day"
            onClick={() => {
              onClose();
              onOpenDay();
            }}
            className="rounded-control px-2 py-1 text-label text-accent-ink hover:bg-hover"
          >
            {t("todos.calendar_open_day")}
          </button>
        </div>
      )}
    </div>,
    document.body,
  );
}

/** A new timed to-do drafted on the axis: its title, an optional note and the absolute start/end moments. */
export interface CalendarDraftInput {
  title: string;
  notes?: string;
  startAt: number;
  endAt: number;
}

/** The draft popover's width in px. */
const DRAFT_W = 300;

/** "HH:MM" in the viewer's local time for a moment (the time input's value shape). */
function timeInputValue(ms: number): string {
  const d = new Date(ms);
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

/** The absolute moment on `day` (local midnight, optionally `dayOffset` calendar days later) an "HH:MM" input means;
 * null for an empty or malformed value. Calendar-day arithmetic keeps a DST transition correct (#9851). */
function momentOnDay(day: number, hm: string, dayOffset = 0): number | null {
  const m = /^(\d{2}):(\d{2})$/.exec(hm);
  if (!m) return null;
  const d = new Date(day);
  d.setDate(d.getDate() + dayOffset);
  d.setHours(Number(m[1]), Number(m[2]), 0, 0);
  return d.getTime();
}

/** Whether `endAt` falls on a later calendar day than `day` (a range crossing midnight: 23:30 + an hour, or a drag to
 * the 24:00 edge). Compared by date parts so a DST midnight shift does not fool it. */
function crossesMidnight(day: number, endAt: number): boolean {
  const a = new Date(day);
  const b = new Date(endAt);
  return a.getFullYear() !== b.getFullYear() || a.getMonth() !== b.getMonth() || a.getDate() !== b.getDate();
}

/** Resolve the end input on `day`, carrying the original range's midnight crossing: while the selection crossed
 * midnight, an end clock at or before the start clock is read as the next day (so 23:30–00:30 stays valid). */
function resolveEndMoment(day: number, endHm: string, startMs: number | null, crossed: boolean): number | null {
  const sameDay = momentOnDay(day, endHm);
  if (sameDay === null) return null;
  if (crossed && startMs !== null && sameDay <= startMs) return momentOnDay(day, endHm, 1);
  return sameDay;
}

/** The light create popover opened by a drag-select or a click on the empty axis (owner request 2): title, optional
 * note, editable start/end times with end >= start validation, Save and Cancel. Enter in any single-line field saves,
 * Escape cancels and drops the draft; a press outside cancels only while the title is still empty, so typed text is not
 * lost. It is placed against the selected block and flipped/clamped inside the viewport by `placeMenu`; a scroll with
 * text typed re-anchors it instead of closing. Title/note are controlled by the axis so a re-selection re-keys the
 * popover but carries the typed text over. */
export function CalendarDraftPopover({
  anchorRect,
  getAnchorRect,
  day,
  startAt,
  endAt,
  title,
  note,
  onTitleChange,
  onNoteChange,
  onSave,
  onClose,
}: {
  anchorRect: DOMRect;
  /** Recomputes the live selection rect (the axis has scrolled since `anchorRect` was captured). */
  getAnchorRect?: () => DOMRect;
  day: number;
  startAt: number;
  endAt: number;
  title: string;
  note: string;
  onTitleChange: (value: string) => void;
  onNoteChange: (value: string) => void;
  /** Saves the draft. Resolve `false` to keep the popover open (e.g. the API failed and the page said so). */
  onSave: (input: CalendarDraftInput) => void | boolean | Promise<void | boolean>;
  onClose: () => void;
}) {
  const box = useRef<HTMLFormElement>(null);
  const titleRef = useRef<HTMLInputElement>(null);
  // The width is clamped to the viewport like placeMenu does, so a narrow phone never overflows.
  const width = Math.min(DRAFT_W, typeof window === "undefined" ? DRAFT_W : window.innerWidth - 16);
  const [place, setPlace] = useState<{ left: number; top: number; width: number } | null>(null);
  const [start, setStart] = useState(() => timeInputValue(startAt));
  const [end, setEnd] = useState(() => timeInputValue(endAt));
  const [busy, setBusy] = useState(false);
  const closeRef = useRef(onClose);
  useLayoutEffect(() => {
    closeRef.current = onClose;
  });
  useEscapeClose(true, onClose);

  const crossed = crossesMidnight(day, endAt);
  const startMs = momentOnDay(day, start);
  const endMs = resolveEndMoment(day, end, startMs, crossed);
  const timeMissing = startMs === null || endMs === null;
  const orderInvalid = startMs !== null && endMs !== null && endMs < startMs;
  const titleEmpty = !title.trim();
  const invalid = titleEmpty || timeMissing || orderInvalid;

  const measure = useCallback(() => {
    if (!box.current) return null;
    const rect = getAnchorRect?.() ?? anchorRect;
    return placeMenu(rect, box.current.offsetHeight, {
      width: DRAFT_W,
      align: "left",
      side: "bottom",
      screenW: window.innerWidth,
      screenH: window.innerHeight,
      gap: 6,
    });
  }, [anchorRect, getAnchorRect]);
  const measureRef = useRef(measure);
  useLayoutEffect(() => {
    measureRef.current = measure;
  });

  // Re-place once the error row appears/disappears (it changes the popover's height), and on every render the keyed
  // selection changes. The equality guard keeps the layout effect from looping on a fresh object.
  useLayoutEffect(() => {
    const next = measure();
    if (!next) return;
    setPlace((prev) =>
      prev && prev.left === next.left && prev.top === next.top && prev.width === next.width ? prev : next,
    );
  }, [measure, orderInvalid]);

  useEffect(() => {
    const down = (e: PointerEvent) => {
      const at = e.target as Node;
      if (box.current?.contains(at)) return;
      // An empty title means the selection was accidental: dismiss and drop the draft. With text typed, keep it.
      if (!titleRef.current?.value.trim()) closeRef.current();
    };
    // The axis scrolling under it would leave it behind: without typed text it dismisses; with text it re-anchors to
    // the moved selection block instead of losing the draft.
    const away = (e: Event) => {
      if (box.current?.contains(e.target as Node)) return;
      if (!titleRef.current?.value.trim()) {
        closeRef.current();
        return;
      }
      const next = measureRef.current();
      if (!next) return;
      setPlace((prev) =>
        prev && prev.left === next.left && prev.top === next.top && prev.width === next.width ? prev : next,
      );
    };
    addEventListener("pointerdown", down, true);
    addEventListener("scroll", away, true);
    titleRef.current?.focus({ preventScroll: true });
    return () => {
      removeEventListener("pointerdown", down, true);
      removeEventListener("scroll", away, true);
    };
  }, []);

  const submit = async () => {
    if (busy || invalid) return;
    setBusy(true);
    try {
      const result = await onSave({ title: title.trim(), notes: note.trim() || undefined, startAt: startMs!, endAt: endMs! });
      if (result === false) return;
      onClose();
    } catch {
      // The caller owns the user-facing failure report; keep the draft open so the owner can retry.
    } finally {
      // A throwing save must not leave the Save button spinning.
      setBusy(false);
    }
  };

  return createPortal(
    <form
      ref={box}
      role="dialog"
      aria-label={t("todos.calendar_draft_title")}
      data-calendar-popover=""
      data-testid="todo-calendar-draft-popover"
      className="fixed z-50 rounded-card bg-surface p-3 shadow-overlay"
      style={{ left: place?.left ?? -9999, top: place?.top ?? -9999, width: place?.width ?? width }}
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
      onKeyDown={(e) => {
        if (e.key !== "Enter" || e.nativeEvent.isComposing) return;
        // A multi-line note keeps Enter as a newline; Cmd/Ctrl+Enter saves there. The current note is a single-line
        // input, where Enter saves like the title and the time fields.
        if ((e.target as HTMLElement).tagName === "TEXTAREA" && !(e.metaKey || e.ctrlKey)) return;
        e.preventDefault();
        void submit();
      }}
    >
      <div className="mb-2 text-label font-semibold text-ink">{t("todos.calendar_draft_title")}</div>
      <input
        ref={titleRef}
        type="text"
        value={title}
        maxLength={200}
        onChange={(e) => onTitleChange(e.target.value)}
        placeholder={t("todos.calendar_draft_title_placeholder")}
        aria-label={t("todos.calendar_draft_title_placeholder")}
        data-testid="todo-calendar-draft-title"
        className={inputClass}
      />
      <input
        type="text"
        value={note}
        maxLength={2000}
        onChange={(e) => onNoteChange(e.target.value)}
        placeholder={t("todos.calendar_draft_note_placeholder")}
        aria-label={t("todos.calendar_draft_note_placeholder")}
        data-testid="todo-calendar-draft-note"
        className={cx(inputClass, "mt-2")}
      />
      <div className="mt-2 flex items-end gap-2">
        <label className="min-w-0 flex-1">
          <span className="mb-1 block text-[12px] font-medium text-ink-2">{t("todos.calendar_draft_start")}</span>
          <input
            type="time"
            value={start}
            onChange={(e) => setStart(e.target.value)}
            aria-label={t("todos.calendar_draft_start")}
            data-testid="todo-calendar-draft-start"
            className={inputClass}
          />
        </label>
        <span aria-hidden className="pb-2 text-ink-3">
          –
        </span>
        <label className="min-w-0 flex-1">
          <span className="mb-1 block text-[12px] font-medium text-ink-2">{t("todos.calendar_draft_end")}</span>
          <input
            type="time"
            value={end}
            onChange={(e) => setEnd(e.target.value)}
            aria-label={t("todos.calendar_draft_end")}
            data-testid="todo-calendar-draft-end"
            className={inputClass}
          />
        </label>
      </div>
      {orderInvalid && (
        <div role="alert" data-testid="todo-calendar-draft-error" className="mt-1.5 text-submeta text-red">
          {t("todos.calendar_draft_end_before_start")}
        </div>
      )}
      <div className="mt-3 flex justify-end gap-2">
        <Button size="sm" tone="secondary" testId="todo-calendar-draft-cancel" type="button" onClick={() => onClose()}>
          {t("todos.calendar_draft_cancel")}
        </Button>
        <Button size="sm" tone="primary" testId="todo-calendar-draft-save" type="submit" busy={busy} disabled={invalid}>
          {t("todos.calendar_draft_save")}
        </Button>
      </div>
    </form>,
    document.body,
  );
}
