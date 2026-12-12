// Personal To-dos as the to-dos calendar (#24893 D3): the To-dos page's own TodoCalendar (day, week, month, year, the
// Chinese calendar's days, dragging to another time or day, ticks with Undo, a click on an empty slot to add), over the
// module's calendar (GET /api/v1/modules/personal-todos/calendar) for the range it draws, as the iPhone has it since
// #24944. Writes are the page's, through the module: a move sets the due date, a tick done, a slot opens the quick add.
// In day view the top half is "Today's work" (date-only and undated open to-dos) and the axis is timed only; dragging a
// row onto the axis sets its time with a default-length end (owner calendar request 5).
// A schedule-only entry (a task with a personal schedule) moves here and opens rather than ticks: its completion is the
// task's. The mode and the day are in the address (/personal-todos/calendar?mode=…&date=…).
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { errorText } from "../../lib/api";
import { useShownManager } from "../../lib/manager-choice";
import { calendarRange, dayKey, schedulePatch, startOfDay, type AxisPlan, type CalendarMode, type DuePatch, weekStartDay } from "../../lib/todo-calendar";
import type { SessionLookup, Todo } from "../../lib/todos";
import { Button } from "../../ui/atoms";
import { t } from "../../i18n";
import { TodoCalendar, type CalendarDraftInput, type CalendarSlot, type ExternalDrop } from "../../views/TodoCalendar";
import { fetchPersonalCalendar, isItemReminding, type PersonalCalendarEntry, type PersonalTodo } from "./api";
import { ListDragGhost, TodayWorkList, selectTodayWork, useListAxisDrag } from "./TodayWorkList";

/** No Agents on a personal to-do: the calendar's state lookup finds none. */
const noSessions: SessionLookup = () => undefined;

/** An entry as the calendar's to-do: due on its day (all day) or at its moment, done or not, its reminder marked. */
export function entryTodo(entry: PersonalCalendarEntry, manager?: string): Todo {
  const at = entry.all_day ? null : entry.due_at ?? null;
  return {
    id: entry.id,
    title: entry.title,
    created_at: "",
    updated_at: "",
    due_at: at,
    due_date: at ? null : entry.day,
    end_at: at && entry.end_at ? entry.end_at : null,
    done_at: entry.done ? entry.due_at || `${entry.day}T00:00:00Z` : null,
    remind_at: entry.reminding ? entry.due_at || `${entry.day}T00:00:00Z` : null,
    item_type: "personal",
    ...(manager ? { manager } : {}),
  };
}

/** An entry moved as `patch` says: due at a moment (with its block end when carried), or all day on a day. */
export function movedEntry(entry: PersonalCalendarEntry, patch: DuePatch): PersonalCalendarEntry {
  if (patch.due_at) {
    return {
      ...entry,
      due_at: patch.due_at,
      all_day: false,
      day: dayKey(Date.parse(patch.due_at)),
      ...(patch.end_at !== undefined ? { end_at: patch.end_at ?? null } : {}),
    };
  }
  return { ...entry, due_at: null, end_at: null, all_day: true, day: patch.due_date ?? entry.day };
}

/** A list item as a calendar entry for the page's open/tick/move handlers (they resolve the full item by id). */
export function itemToCalendarEntry(item: PersonalTodo, day: number): PersonalCalendarEntry {
  const timed = item.due_at && !Number.isNaN(Date.parse(item.due_at)) ? item.due_at : null;
  return {
    id: item.id,
    title: item.title,
    day: item.due_date ?? dayKey(day),
    due_at: timed,
    end_at: timed ? item.end_at ?? null : null,
    all_day: !timed,
    done: Boolean(item.done_at),
    reminding: isItemReminding(item),
    schedule_only: item.schedule_only,
  };
}

export function PersonalCalendarView({
  manager,
  refreshSeq,
  mode,
  anchor,
  selectedId,
  items,
  onMode,
  onAnchor,
  onOpen,
  onToggleDone,
  onMove,
  onAdd,
  onCreate,
  onShowList,
}: {
  manager?: string;
  refreshSeq: number;
  mode: CalendarMode;
  anchor: number;
  selectedId?: string;
  /** The page's loaded to-dos, for the day split's "Today's work" list (date-only and undated open ones). */
  items?: readonly PersonalTodo[];
  onMode: (mode: CalendarMode, day?: number) => void;
  onAnchor: (day: number) => void;
  onOpen: (entry: PersonalCalendarEntry) => void;
  onToggleDone: (entry: PersonalCalendarEntry, done: boolean) => void;
  /** Saves a move through the module: true once saved; a failure the page says, and the calendar puts the to-do back. */
  onMove: (entry: PersonalCalendarEntry, patch: DuePatch) => Promise<boolean>;
  onAdd: (slot: CalendarSlot) => void;
  /** Creates a timed to-do from the axis draft popover; resolves the saved item, or null when it failed. */
  onCreate: (input: CalendarDraftInput) => Promise<PersonalTodo | null>;
  onShowList: () => void;
}) {
  const shown = useShownManager();
  const activeManager = manager ?? shown;
  const first = useMemo(() => weekStartDay(), []);
  const [showDone, setShowDone] = useState(false);
  const [entries, setEntries] = useState<PersonalCalendarEntry[]>([]);
  const [error, setError] = useState("");
  const loadSeq = useRef(0);
  const loadAbort = useRef<AbortController | null>(null);

  // what the calendar draws, the pages either side as it reads them: from inclusive, to exclusive
  const [from, to] = calendarRange(mode, anchor, first);
  const fromDay = dayKey(from);
  const toDay = dayKey(to);

  const load = useCallback(async () => {
    loadAbort.current?.abort();
    const controller = new AbortController();
    loadAbort.current = controller;
    const seq = ++loadSeq.current;
    setError("");
    try {
      const res = await fetchPersonalCalendar(fromDay, toDay, true, controller.signal, activeManager);
      if (seq !== loadSeq.current || controller.signal.aborted) return;
      setEntries(res.entries);
    } catch (e) {
      if (seq !== loadSeq.current || controller.signal.aborted) return;
      setError(errorText(e));
    }
  }, [activeManager, fromDay, toDay]);

  useEffect(() => {
    setEntries([]);
    setError("");
  }, [activeManager]);

  useEffect(() => {
    void load();
    return () => {
      loadSeq.current++;
      loadAbort.current?.abort();
      loadAbort.current = null;
    };
  }, [load, refreshSeq]);

  const byId = useMemo(() => new Map(entries.map((e) => [e.id, e])), [entries]);
  const todos = useMemo(() => entries.map((e) => entryTodo(e, manager)), [entries, manager]);

  // Day view splits into "Today's work" on top and the timed-only axis below (owner request 5).
  const split = mode === "day";
  const anchorDay = useMemo(() => startOfDay(anchor), [anchor]);
  const work = useMemo(() => selectTodayWork(items ?? [], anchorDay), [items, anchorDay]);
  const axisPlanRef = useRef<AxisPlan | null>(null);

  // A row dropped on the axis: schedule a default-length block and add it to the drawn entries at once.
  const scheduleItem = useCallback(
    async (item: PersonalTodo, at: number) => {
      const patch = schedulePatch(at);
      const entry = itemToCalendarEntry(item, anchorDay);
      const ok = await onMove(entry, patch);
      if (!ok) return;
      const scheduled: PersonalCalendarEntry = {
        ...entry,
        due_at: patch.due_at ?? null,
        end_at: patch.end_at ?? null,
        all_day: false,
        day: dayKey(at),
      };
      setEntries((list) => [...list.filter((e) => e.id !== item.id), scheduled]);
    },
    [anchorDay, onMove],
  );
  const listDrag = useListAxisDrag(axisPlanRef, scheduleItem);
  // The draft popover saved: create through the page and draw the new block at once; the refresh read confirms it.
  const createDraft = useCallback(
    async (input: CalendarDraftInput): Promise<boolean> => {
      const created = await onCreate(input);
      if (!created) return false;
      const entry = itemToCalendarEntry(created, startOfDay(input.startAt));
      setEntries((list) => (list.some((e) => e.id === created.id) ? list : [...list, entry]));
      return true;
    },
    [onCreate],
  );
  const openItem = useCallback((item: PersonalTodo) => onOpen(itemToCalendarEntry(item, anchorDay)), [anchorDay, onOpen]);
  const toggleItem = useCallback(
    (item: PersonalTodo, done: boolean) => onToggleDone(itemToCalendarEntry(item, anchorDay), done),
    [anchorDay, onToggleDone],
  );

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-2" data-testid="personal-calendar">
      {error && (
        <div role="alert" className="flex shrink-0 flex-wrap items-center justify-between gap-2 rounded-card bg-surface px-4 py-3 text-meta text-red shadow-card">
          <span>{t("personal-todos.load_failed", { error })}</span>
          <Button size="sm" tone="secondary" icon="retry" onClick={() => void load()}>
            {t("personal-todos.retry")}
          </Button>
        </div>
      )}
      {split && items && (
        <TodayWorkList
          dated={work.dated}
          undated={work.undated}
          draggingId={listDrag.ghost?.item.id}
          onOpen={openItem}
          onToggleDone={toggleItem}
          onRowPointerDown={listDrag.start}
        />
      )}
      {/* the calendar draws its own card: none around it (#27121) */}
      <div className="flex min-h-0 flex-1 flex-col">
        <TodoCalendar
          todos={todos}
          lookup={noSessions}
          mode={mode}
          anchor={anchor}
          showDone={showDone}
          selectedId={selectedId}
          timedOnly={split}
          axisPlanRef={split ? axisPlanRef : undefined}
          externalDrop={(split ? listDrag.hover : null) as ExternalDrop | null}
          onMode={onMode}
          onAnchor={onAnchor}
          onShowDone={setShowDone}
          onOpen={(id) => {
            const entry = byId.get(id);
            if (entry) onOpen(entry);
          }}
          onAdd={onAdd}
          onCreateDraft={createDraft}
          onShowList={onShowList}
          onMove={async (id, patch) => {
            const entry = byId.get(id);
            if (!entry || !(await onMove(entry, patch))) return;
            // saved: drawn where it went until the next read says so too
            setEntries((list) => list.map((e) => (e.id === id ? movedEntry(e, patch) : e)));
          }}
          onToggleDone={(todo, done) => {
            const entry = byId.get(todo.id);
            if (!entry) return;
            // a task with a personal schedule completes on the task: its tick opens it
            if (entry.schedule_only) onOpen(entry);
            else onToggleDone(entry, done);
          }}
        />
      </div>
      <ListDragGhost ghost={listDrag.ghost} />
    </div>
  );
}
