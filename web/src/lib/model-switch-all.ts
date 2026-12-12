// Switch all models (docs/assistant/model-config.md "Switch all models"): preview, apply and undo through the
// selected Manager. The hub decides every change; this file only calls it and words what it said.
import { api } from "./api";
import { MANAGER_HEADER } from "./manager-choice";
import type { ModelConfigurationBody } from "./model-config";
import type { ModelSwitchAllRequest, ModelSwitchAllResult, ModelSwitchSources } from "./model-switch-all-wire";

const managerHeaders = (manager?: string) => (manager ? { [MANAGER_HEADER]: manager } : undefined);

/** The catalog offers Switch all models only when the Manager and the Hub both support it. */
export function canSwitchAll(catalog: ModelConfigurationBody | null | undefined): boolean {
  return catalog?.switch_all === true;
}

export const modelSwitchSources = (manager?: string) =>
  api<ModelSwitchSources>("/model-config/switch-sources", { headers: managerHeaders(manager) });

export function switchAllModels(request: ModelSwitchAllRequest, manager?: string): Promise<ModelSwitchAllResult> {
  return api<ModelSwitchAllResult>("/model-config/switch-all", { method: "POST", json: request, headers: managerHeaders(manager) });
}
