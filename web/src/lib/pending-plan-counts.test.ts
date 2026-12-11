import { expect, it } from "vitest";
import { dispatchedCounts, pendingPlanCounts } from "./pending-plan-counts";
import { totalCounts } from "./direction-names";
import type { TaskPlan } from "./feed";
import { makeSessionLookup, type Todo } from "./todos";
import type { Session } from "./types";

it("counts each open plan once, including unlisted routine sources, within its manager", () => {
  const plan = (id: string, conversation: string, manager?: string, state: TaskPlan["state"] = "open"): TaskPlan => ({ id, conversation, manager, state, tasks: [] });
  const base = new Map([["lead", { running: true, needs_you: 2 }]]);
  const plans = { lead: plan("lead-plan", "lead", "home"), routine: plan("routine-plan", "unlisted-routine", "home"),
    other: plan("other", "work-chat", "work"), legacy: plan("legacy", "known"), unknown: plan("unknown", "unknown"),
    health: { ...plan("health", "health-chat", "home"), space: "health" },
    space: { ...plan("space", "space-chat", "home"), space: "zz-notes" },
    done: plan("done", "lead", "home", "dismissed") };
  const got = pendingPlanCounts(base, plans, "home", new Set(["lead", "known"]));
  expect(got.get("lead")).toEqual({ running: true, needs_you: 3 });
  expect(got.get("unlisted-routine")?.needs_you).toBe(1);
  expect(got.get("known")?.needs_you).toBe(1);
  expect(got.has("work-chat")).toBe(false);
  expect(got.has("unknown")).toBe(false);
  expect(got.has("health-chat")).toBe(false);
  // a domain space's plan waits on the owner like any conversation's; Health's stay in Health
  expect(got.get("space-chat")?.needs_you).toBe(1);
  expect(totalCounts(got, [...got.keys()])).toEqual({ running: true, needs_you: 6 });
  expect(base.get("lead")?.needs_you).toBe(2);
});

const task: Todo = { id: "task", title: "Task", origin: "chat", created_at: "", updated_at: "", agents: [{ machine_id: "machine", session_id: "agent", linked_at: "" }] };
const agent: Session = { machine_id: "machine", session_id: "agent", title: "Task", cwd: "", status: "running", state: "working" };

it("marks owned conversations with working dispatched tasks without changing base counts", () => {
  const base = new Map([["chat", { running: false, needs_you: 2, user_check: 3 }], ["other", { running: true, needs_you: 1 }]]);
  const got = dispatchedCounts(base, [task], makeSessionLookup([agent]), new Set(["chat"]));
  expect(got.get("chat")).toEqual({ running: true, needs_you: 2, user_check: 3 });
  expect(got.get("other")).toBe(base.get("other"));
  expect(base.get("chat")?.running).toBe(false);
  expect(dispatchedCounts(new Map(), [task], makeSessionLookup([agent]), new Set(["chat"])).get("chat")).toEqual({ running: true, needs_you: 0 });
});

it.each([
  { todo: { ...task, done_at: "2026-12-01" }, session: agent, owned: ["chat"] },
  { todo: { ...task, cancelled_at: "2026-12-01" }, session: agent, owned: ["chat"] },
  { todo: task, session: { ...agent, state: "needs_you" as const }, owned: ["chat"] },
  { todo: { ...task, agents: [{ ...task.agents![0], released_at: "2026-12-01" }] }, session: agent, owned: ["chat"] },
  { todo: task, session: agent, owned: ["another"] },
])("leaves non-working or unowned origins untouched: %#", ({ todo, session, owned }) => {
  expect(dispatchedCounts(new Map(), [todo], makeSessionLookup([session]), new Set(owned)).size).toBe(0);
});
