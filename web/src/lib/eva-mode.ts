// The main chat's eva switch (views/chat/EvaSwitch.tsx, next to the composer's model pill): the assistant's `eva_mode` on
// the hub, "on" or "off" (server/internal/assistant/eva_context.go). On, each message the user sends to the main
// conversation carries eva's background memory, and the reply says how much ("eva · N", views/chat/EvaMark.tsx). A hub
// that reports neither value (an older one, or one with the retired "shadow") gets no switch.
// The change shows at once and goes back if the hub says no (the caller says why); what the hub answers is what stays.
import { api } from "./api";
import { getState, patchAssistant } from "./store";
import type { AssistantInfo } from "./types";

export type EvaMode = "on" | "off";

/** The switch's state from the hub's copy of the assistant; undefined: this hub has no switch. */
export function evaModeOf(a: Pick<AssistantInfo, "eva_mode"> | null | undefined): EvaMode | undefined {
  const m = a?.eva_mode;
  return m === "on" || m === "off" ? m : undefined;
}

export async function saveEvaMode(on: boolean): Promise<void> {
  const was = getState().assistant?.eva_mode;
  const mode: EvaMode = on ? "on" : "off";
  patchAssistant({ eva_mode: mode });
  try {
    const r = await api<{ eva_mode?: string }>("/assistant", { method: "PUT", json: { eva_mode: mode } });
    patchAssistant({ eva_mode: evaModeOf(r) ?? mode });
  } catch (e) {
    patchAssistant({ eva_mode: was });
    throw e;
  }
}
