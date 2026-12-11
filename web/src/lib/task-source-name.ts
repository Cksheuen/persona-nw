import { useMemo } from "react";
import { t } from "../i18n";
import { backgroundSupervisorTitle } from "./background-supervisor";
import { conversationTitle } from "./conversations";
import { useDirectionName } from "./direction-names";
import { useStore } from "./store";
import { findTaskSource, taskSourceId, type TaskSource } from "./task-source";
import type { Todo } from "./todos";

/** How the source conversation is called: the main chat's and the background supervisor's own names, a direction's name,
 *  else the conversation's title; the caller supplies its own localized fallback for an unknown source. */
export function sourceName(source: TaskSource): string | undefined {
  switch (source.kind) {
    case "main": return t("sidebar.main_chat");
    case "background": return backgroundSupervisorTitle(source.row);
    case "direction": return source.direction!;
    case "conversation": return conversationTitle(source.row!);
    default: return undefined;
  }
}

/** The source of `todo` as this conversation's rows see it, or undefined when no label is drawn (see lib/task-source.ts). */
export function useTaskSource(todo: Todo | undefined, conversation: string): TaskSource | undefined {
  const id = taskSourceId(todo, conversation);
  const assistant = useStore((s) => id ? s.assistant : undefined);
  const useSummaries = useStore((s) => Boolean(id) && s.features.includes("sessions_list"));
  const summaries = useStore((s) => id ? s.sessionSummaries : undefined);
  const byMachine = useStore((s) => id ? s.sessions : undefined);
  const direction = useDirectionName(id ?? "");
  return useMemo(() => {
    if (!id) return undefined;
    // the paged list's window first, then any full row an earlier page left in the store (an archived one, say)
    const loaded = Object.values(byMachine ?? {}).flat();
    return findTaskSource(id, { main: assistant?.main, backgroundSupervisor: assistant?.background_supervisor, rows: [assistant?.conversations, useSummaries ? summaries : undefined, loaded], directions: direction ? new Map([[id, direction]]) : undefined });
  }, [id, assistant, useSummaries, summaries, byMachine, direction]);
}

