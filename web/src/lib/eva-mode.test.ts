import { beforeEach, describe, expect, it, vi } from "vitest";

const { state, request } = vi.hoisted(() => ({
  state: { assistant: { eva_mode: "off" } as { eva_mode?: string } | null },
  request: vi.fn(),
}));
vi.mock("./api", async (orig) => ({ ...(await orig<typeof import("./api")>()), api: (...args: unknown[]) => request(...args) }));
vi.mock("./store", () => ({
  getState: () => state,
  patchAssistant: (patch: { eva_mode?: string }) => {
    if (state.assistant) state.assistant = { ...state.assistant, ...patch };
  },
}));

import { evaModeOf, saveEvaMode } from "./eva-mode";

describe("the main chat's eva switch", () => {
  beforeEach(() => {
    state.assistant = { eva_mode: "off" };
    request.mockReset();
  });

  it("is there only on a hub that says on or off", () => {
    expect(evaModeOf({ eva_mode: "on" })).toBe("on");
    expect(evaModeOf({ eva_mode: "off" })).toBe("off");
    expect(evaModeOf({ eva_mode: "shadow" })).toBeUndefined();
    expect(evaModeOf({})).toBeUndefined();
    expect(evaModeOf(null)).toBeUndefined();
  });

  it("shows the change before the hub answers, sends only that field, and keeps what the hub says", async () => {
    let answer: (v: unknown) => void = () => {};
    request.mockReturnValue(new Promise((r) => (answer = r)));
    const saving = saveEvaMode(true);
    expect(state.assistant?.eva_mode).toBe("on");
    expect(request).toHaveBeenCalledWith("/assistant", { method: "PUT", json: { eva_mode: "on" } });
    answer({ eva_mode: "off" }); // the hub has the last word
    await saving;
    expect(state.assistant?.eva_mode).toBe("off");
  });

  it("goes back when the hub says no, and says why", async () => {
    request.mockRejectedValue(new Error("offline"));
    await expect(saveEvaMode(true)).rejects.toThrow("offline");
    expect(state.assistant?.eva_mode).toBe("off");
  });
});
