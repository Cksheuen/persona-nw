// @vitest-environment jsdom
import { beforeEach, expect, it, vi } from "vitest";
import { renderToStaticMarkup } from "react-dom/server";
vi.hoisted(() => {
  window.matchMedia = (() => ({ matches: false, addEventListener() {}, removeEventListener() {} })) as unknown as typeof window.matchMedia;
});
import { SessionRow } from "./shell/navigation/SidebarRows";
import { putTodo, reset, upsertSession } from "../lib/store";
import { t } from "../i18n";
import type { Session } from "../lib/types";
const session: Session = { machine_id: "machine", session_id: "agent", title: "Task", cwd: "", status: "idle", state: "idle", todo: { id: "task", title: " Task " } };
const props = { s: session, k: "agent", reg: () => () => {}, hover: () => {}, active: false, to: { name: "session", mid: "machine", sid: "agent" } as const, go: () => () => {} };
beforeEach(() => reset());
it.each([
  { title: "Task", origin: "chat", underTodo: true, changed: true },
  { title: "Different", origin: "chat", underTodo: true, changed: false },
  { title: "Task", origin: undefined, underTodo: true, changed: false },
  { title: "Task", origin: "chat", underTodo: false, changed: false },
])("shows the full source only for duplicate titles under a to-do: %#", ({ title, origin, underTodo, changed }) => {
  upsertSession({ ...session, session_id: "chat", title: "Travel planning with the family", assistant: true, todo: undefined });
  putTodo({ id: "task", title: "Task", origin, created_at: "", updated_at: "", supervision: { supervisor: "fallback" } }, true);
  const html = renderToStaticMarkup(<SessionRow {...props} s={{ ...session, title }} underTodo={underTodo} />);
  const source = t("sidebar.source_from", { name: "Travel planning with the family" });
  if (changed) {
    expect(html).not.toContain(`title="${source}"`);
    expect(html).toContain(`>${source}</span>`);
  } else {
    expect(html).not.toContain(source);
    expect(html).toContain(`>${title}</span>`);
  }
});
