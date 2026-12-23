// @vitest-environment jsdom
// The main chat's eva switch (lib/eva-mode.ts) and the reply's "eva · N" (EvaMark): the switch shows the hub's value,
// flips at once on a click and goes back with a toast when the hub says no; a hub without the setting gets none.
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import { getState, patchAssistant } from "../../lib/store";
import type { AssistantInfo } from "../../lib/types";

const request = vi.hoisted(() => vi.fn());
vi.mock("../../lib/api", async (orig) => ({ ...(await orig<typeof import("../../lib/api")>()), api: (...args: unknown[]) => request(...args) }));
const toast = vi.hoisted(() => vi.fn());
vi.mock("../../ui/atoms", async (orig) => ({ ...(await orig<typeof import("../../ui/atoms")>()), toast }));

const { EvaSwitch } = await import("./EvaSwitch");
const { EvaMark } = await import("./EvaMark");

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root | null = null;
let host: HTMLDivElement;

function seed(extra: Partial<AssistantInfo>) {
  Object.assign(getState(), { assistant: { machine_id: "hub", main: "c1", conversations: [], ...extra } });
}

async function draw() {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  await act(async () => root!.render(<EvaSwitch />));
  return () => host.querySelector<HTMLButtonElement>("[data-eva-switch]");
}

beforeEach(() => {
  request.mockReset();
  toast.mockReset();
});
afterEach(() => {
  act(() => root?.unmount());
  root = null;
  host?.remove();
});

describe("the eva switch", () => {
  it("is not there on a hub without the setting (or with the retired shadow)", async () => {
    seed({});
    expect((await draw())()).toBeNull();
    act(() => root?.unmount());
    seed({ eva_mode: "shadow" });
    expect((await draw())()).toBeNull();
  });

  it("shows the hub's value as a switch", async () => {
    seed({ eva_mode: "on" });
    const button = await draw();
    expect(button()?.getAttribute("role")).toBe("switch");
    expect(button()?.getAttribute("aria-checked")).toBe("true");
    expect(button()?.getAttribute("aria-label")).toBe(t("chat-modelpill.eva_label"));
    expect(button()?.title).toBe(t("chat-modelpill.eva_on_title"));
    expect(button()?.textContent).toBe("eva");
  });

  it("turns on at once and keeps it when the hub agrees", async () => {
    seed({ eva_mode: "off" });
    let answer: (v: unknown) => void = () => {};
    request.mockReturnValue(new Promise((r) => (answer = r)));
    const button = await draw();
    await act(async () => button()!.click());
    expect(button()?.getAttribute("aria-checked")).toBe("true");
    expect(button()?.disabled).toBe(true);
    expect(request).toHaveBeenCalledWith("/assistant", { method: "PUT", json: { eva_mode: "on" } });
    await act(async () => answer({ eva_mode: "on" }));
    expect(getState().assistant?.eva_mode).toBe("on");
    expect(button()?.disabled).toBe(false);
    expect(toast).not.toHaveBeenCalled();
  });

  it("goes back and says why when the hub refuses", async () => {
    seed({ eva_mode: "off" });
    request.mockRejectedValue(new Error("hub offline"));
    const button = await draw();
    await act(async () => button()!.click());
    expect(button()?.getAttribute("aria-checked")).toBe("false");
    expect(getState().assistant?.eva_mode).toBe("off");
    expect(toast).toHaveBeenCalledWith(t("chat-modelpill.eva_failed", { reason: "hub offline" }), "error");
  });

  it("follows the hub's copy when it changes elsewhere", async () => {
    seed({ eva_mode: "off" });
    const button = await draw();
    await act(async () => patchAssistant({ eva_mode: "on" }));
    expect(button()?.getAttribute("aria-checked")).toBe("true");
  });
});

describe("the reply's eva mark", () => {
  it("says how many lines, the tooltip how many tokens", () => {
    const html = renderToStaticMarkup(<EvaMark eva={{ items: 4, tokens: 812 }} />);
    expect(html).toContain(">eva · 4<");
    expect(html).toContain(`title="${t("chat-modelpill.eva_mark_title", { count: 4, tokens: 812 })}"`);
    expect(t("chat-modelpill.eva_mark_title", { count: 1, tokens: 30 })).not.toBe("chat-modelpill.eva_mark_title");
  });
});
