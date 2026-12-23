import type { LeaderCounts } from "./direction-names";
import { todoStatus, type Todo, type SessionLookup } from "./todos";
import type { TaskPlan } from "./feed";

/** One pending plan adds one request to its source conversation; tasks within a plan are one decision. Health's plans
 *  stay in Health; a domain space's count like any conversation's. */
export function pendingPlanCounts(base: ReadonlyMap<string, LeaderCounts>, plans: Record<string, TaskPlan>, manager: string, owned: ReadonlySet<string>): Map<string, LeaderCounts> {
  const counts = new Map(base);
  for (const plan of Object.values(plans)) {
    if (plan.state !== "open" || plan.space === "health" || (plan.manager ? plan.manager !== manager : !owned.has(plan.conversation))) continue;
    const before = counts.get(plan.conversation) ?? { running: false, needs_you: 0 };
    counts.set(plan.conversation, { ...before, needs_you: before.needs_you + 1 });
  }
  return counts;
}

/** Open dispatched work keeps its owning conversation's working mark visible. */
export function dispatchedCounts(base: ReadonlyMap<string, LeaderCounts>, todos: readonly Todo[], lookup: SessionLookup, owned: ReadonlySet<string>): Map<string, LeaderCounts> {
  const counts = new Map(base);
  for (const todo of todos) {
    if (!todo.origin || !owned.has(todo.origin) || todo.done_at || todo.cancelled_at || todoStatus(todo, lookup) !== "working") continue;
    counts.set(todo.origin, { ...(counts.get(todo.origin) ?? { needs_you: 0 }), running: true });
  }
  return counts;
}
