// The day view's top half (owner calendar request 5): "Today's work" — the day's date-only to-dos and the open ones
// without a date — above the time axis, which shows only timed to-dos. A row is dragged onto the axis to give it a time:
// the drag maps the pointer through TodoCalendar's exposed axis plan and schedules a 60-minute block (reuse onMove with
// due_at + end). Clicking a row opens it; its tick completes it.
import { useCallback, useState, type PointerEvent as ReactPointerEvent, type RefObject } from "react";
import { t } from "../../i18n";
import { axisMinutes, dayKey, dropOnAxis, sameDay, type AxisPlan } from "../../lib/todo-calendar";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { isItemSomeday, type PersonalTodo } from "./api";

/** Where a row dragged from the list would be scheduled on the axis. */
export interface ListAxisDrop {
  day: number;
  at: number;
}

/** A touch drag starts after a still hold (a swipe scrolls the list); a mouse after a few px. */
const HOLD_MS = 350;
const MOVE_SLOP = 5;

/** The open to-dos for one day that have no time: dated that day without a moment, plus undated ones. Timed to-dos for
 * the day stay on the axis; dated others belong to their own day; done and someday items are left out. */
export function selectTodayWork(items: readonly PersonalTodo[], dayMs: number, now = Date.now()): { dated: PersonalTodo[]; undated: PersonalTodo[] } {
  const key = dayKey(dayMs);
  const dated: PersonalTodo[] = [];
  const undated: PersonalTodo[] = [];
  for (const item of items) {
    if (item.done_at || isItemSomeday(item, now)) continue;
    const at = item.due_at ? Date.parse(item.due_at) : NaN;
    if (Number.isFinite(at)) continue; // a moment, on the axis (today) or another day
    if (item.due_date) {
      if (item.due_date === key) dated.push(item);
    } else {
      undated.push(item);
    }
  }
  return { dated, undated };
}

/** The click a drag ends with neither opens the row nor toggles anything. */
function swallowNextClick() {
  const stop = (e: MouseEvent) => {
    e.stopPropagation();
    e.preventDefault();
  };
  window.addEventListener("click", stop, { capture: true, once: true });
  setTimeout(() => window.removeEventListener("click", stop, { capture: true }), 0);
}

/** Drags a work-list row onto the calendar axis. `planRef` is TodoCalendar's layout; `onSchedule` receives the item and
 * the snapped start moment. `hover` is the axis preview; `ghost` follows the pointer. */
export function useListAxisDrag(planRef: RefObject<AxisPlan | null>, onSchedule: (item: PersonalTodo, at: number) => void) {
  const [hover, setHover] = useState<ListAxisDrop | null>(null);
  const [ghost, setGhost] = useState<{ item: PersonalTodo; x: number; y: number } | null>(null);

  const start = useCallback(
    (item: PersonalTodo, ev: ReactPointerEvent<HTMLElement>) => {
      if (ev.button !== 0 || ev.ctrlKey || ev.metaKey || ev.shiftKey || ev.altKey) return;
      const id = ev.pointerId;
      const x0 = ev.clientX;
      const y0 = ev.clientY;
      const touch = ev.pointerType === "touch";
      let active = false;
      let drop: ListAxisDrop | null = null;
      const dropAt = (x: number, y: number) => {
        const el = document.elementFromPoint(x, y)?.closest<HTMLElement>("[data-drop='axis']");
        if (!el || !planRef.current) {
          drop = null;
          setHover(null);
          return;
        }
        const day = Number(el.dataset.day);
        if (!Number.isFinite(day)) {
          drop = null;
          setHover(null);
          return;
        }
        const minutes = axisMinutes(planRef.current, y - el.getBoundingClientRect().top);
        const landed = dropOnAxis(day, minutes);
        if (landed.at === undefined || !sameDay(landed.day, day)) {
          drop = null;
          setHover(null);
          return;
        }
        drop = { day: landed.day, at: landed.at };
        setHover(drop);
      };
      const begin = () => {
        active = true;
        setGhost({ item, x: x0, y: y0 });
      };
      const hold = touch ? setTimeout(begin, HOLD_MS) : undefined;
      const move = (e: PointerEvent) => {
        if (e.pointerId !== id) return;
        if (!active) {
          if (Math.hypot(e.clientX - x0, e.clientY - y0) <= MOVE_SLOP) return;
          if (touch) return end(); // moved before the hold: a swipe, the list's to scroll
          begin();
        }
        setGhost({ item, x: e.clientX, y: e.clientY });
        dropAt(e.clientX, e.clientY);
      };
      const up = (e: PointerEvent) => {
        if (e.pointerId !== id) return;
        const wasActive = active;
        const landed = drop;
        end();
        if (!wasActive) return;
        swallowNextClick();
        if (landed) onSchedule(item, landed.at);
      };
      const lost = (e: PointerEvent) => {
        if (e.pointerId === id) end();
      };
      function end() {
        clearTimeout(hold);
        window.removeEventListener("pointermove", move);
        window.removeEventListener("pointerup", up);
        window.removeEventListener("pointercancel", lost);
        setHover(null);
        setGhost(null);
      }
      window.addEventListener("pointermove", move);
      window.addEventListener("pointerup", up);
      window.addEventListener("pointercancel", lost);
    },
    [planRef, onSchedule],
  );

  return { hover, ghost, start };
}

function WorkRow({
  item,
  dragging,
  onOpen,
  onToggleDone,
  onPointerDown,
}: {
  item: PersonalTodo;
  dragging: boolean;
  onOpen: (item: PersonalTodo) => void;
  onToggleDone: (item: PersonalTodo, done: boolean) => void;
  onPointerDown: (item: PersonalTodo, ev: ReactPointerEvent<HTMLElement>) => void;
}) {
  return (
    <div
      data-testid="today-work-row"
      data-todo-id={item.id}
      onPointerDown={(ev) => onPointerDown(item, ev)}
      className={cx("group flex min-w-0 touch-pan-y items-center gap-1.5 rounded-control px-1.5 py-1 hover:bg-hover", dragging && "opacity-40")}
    >
      <Icon name="grip" size={14} className="shrink-0 cursor-grab text-ink-3/50 active:cursor-grabbing" aria-hidden />
      <button
        type="button"
        role="checkbox"
        aria-checked={false}
        aria-label={item.title}
        title={t("todos.complete_todo")}
        data-testid="today-work-tick"
        onPointerDown={(ev) => ev.stopPropagation()}
        onClick={(ev) => {
          ev.stopPropagation();
          onToggleDone(item, true);
        }}
        className="touch-hit -m-1 flex shrink-0 items-center justify-center p-1 text-transparent hover:text-accent-ink"
      >
        <span className="flex size-3.5 items-center justify-center rounded-full border-[1.5px] border-ink-3 transition-colors" />
      </button>
      <button type="button" data-testid="today-work-open" onClick={() => onOpen(item)} className="flex min-w-0 flex-1 items-center gap-1.5 py-0.5 text-left text-label">
        {item.priority === "high" && <Icon name="flag" size={11} className="shrink-0 text-orange" />}
        <span className="min-w-0 truncate text-ink">{item.title}</span>
      </button>
    </div>
  );
}

/** The top half of the day split: the day's undated/time-less to-dos and the open undated ones. */
export function TodayWorkList({
  dated,
  undated,
  draggingId,
  onOpen,
  onToggleDone,
  onRowPointerDown,
}: {
  dated: readonly PersonalTodo[];
  undated: readonly PersonalTodo[];
  draggingId?: string;
  onOpen: (item: PersonalTodo) => void;
  onToggleDone: (item: PersonalTodo, done: boolean) => void;
  onRowPointerDown: (item: PersonalTodo, ev: ReactPointerEvent<HTMLElement>) => void;
}) {
  const total = dated.length + undated.length;
  return (
    <section data-testid="today-work" aria-label={t("personal-todos.today_work_title")} className="flex max-h-[38%] shrink-0 flex-col rounded-card bg-surface shadow-card">
      <header className="flex shrink-0 items-baseline gap-2 px-4 pt-3 pb-1">
        <h3 className="text-label font-semibold text-ink">{t("personal-todos.today_work_title")}</h3>
        {total > 0 && <span className="text-submeta text-ink-3 tabular-nums">{total}</span>}
        <span className="ml-auto hidden text-submeta text-ink-3 sm:inline">{t("personal-todos.today_work_drag_hint")}</span>
      </header>
      <div className="min-h-0 overflow-y-auto px-2 pb-2">
        {total === 0 && <p className="px-2 py-1.5 text-submeta text-ink-3">{t("personal-todos.today_work_empty")}</p>}
        {dated.map((item) => (
          <WorkRow key={item.id} item={item} dragging={draggingId === item.id} onOpen={onOpen} onToggleDone={onToggleDone} onPointerDown={onRowPointerDown} />
        ))}
        {undated.length > 0 && (
          <>
            {dated.length > 0 && <div className="px-2 pt-1.5 pb-0.5 text-submeta text-ink-3">{t("personal-todos.today_work_unscheduled")}</div>}
            {undated.map((item) => (
              <WorkRow key={item.id} item={item} dragging={draggingId === item.id} onOpen={onOpen} onToggleDone={onToggleDone} onPointerDown={onRowPointerDown} />
            ))}
          </>
        )}
      </div>
    </section>
  );
}

/** The floating chip following a list row being dragged. */
export function ListDragGhost({ ghost }: { ghost: { item: PersonalTodo; x: number; y: number } | null }) {
  if (!ghost) return null;
  return (
    <div
      aria-hidden
      className="pointer-events-none fixed z-50 max-w-56 truncate rounded-chip bg-surface px-2.5 py-1 text-label shadow-overlay ring-2 ring-accent"
      style={{ left: Math.min(ghost.x + 14, window.innerWidth - 240), top: ghost.y + 14 }}
    >
      {ghost.item.title}
    </div>
  );
}
