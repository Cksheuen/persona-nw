// @vitest-environment jsdom
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../../i18n";
import type { TodoAsk } from "../../lib/todos";
import { DecisionVisualEvidence } from "./DecisionVisualEvidence";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const blobMock = vi.fn();

vi.mock("../../lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../lib/api")>();
  return {
    ...actual,
    apiBlob: (...args: unknown[]) => blobMock(...args),
    credentialOwner: () => "owner-1",
  };
});

const todo = { id: "todo-1", manager: "m1" };

function mount(ask: TodoAsk) {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  act(() => {
    root.render(<DecisionVisualEvidence ask={ask} todo={todo} />);
  });
  return { host, root };
}

async function flush() {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
}

describe("DecisionVisualEvidence rejected screenshots (#28548)", () => {
  beforeEach(() => {
    blobMock.mockReset();
    URL.createObjectURL = vi.fn(() => "blob:mock-url");
    URL.revokeObjectURL = vi.fn();
  });

  afterEach(() => {
    vi.restoreAllMocks();
    document.body.innerHTML = "";
  });

  it("renders the allowed image and marks the server-rejected one unavailable", async () => {
    blobMock.mockResolvedValue(new Blob(["png"], { type: "image/png" }));
    const ask = {
      visual_evidence: {
        screenshots: [
          { label: "Allowed chart", image_url: "/api/v1/todos/todo-1/images/decision-2026-01-01T00:00:00Z-0" },
          { label: "Outside scratch", unavailable: true },
        ],
      },
    } as unknown as TodoAsk;

    const { host, root } = mount(ask);
    await flush();

    expect(host.querySelector("img")).not.toBeNull();
    expect(host.textContent).toContain("Allowed chart");
    const missing = host.querySelector('[data-image-unavailable="true"]');
    expect(missing).not.toBeNull();
    expect(missing?.textContent).toContain("Outside scratch");
    expect(missing?.textContent).toContain(t("todos.image_unavailable"));
    // The rejected shot never triggers a blob fetch and never shows a broken image.
    expect(blobMock).toHaveBeenCalledTimes(1);
    root.unmount();
  });

  it("marks an image unavailable when the hub cannot serve its URL", async () => {
    blobMock.mockRejectedValue(new Error("404"));
    const ask = {
      visual_evidence: {
        screenshots: [
          { label: "Vanished shot", image_url: "/api/v1/todos/todo-1/images/decision-2026-01-01T00:00:00Z-1" },
        ],
      },
    } as unknown as TodoAsk;

    const { host, root } = mount(ask);
    await flush();

    expect(host.querySelector("img")).toBeNull();
    const missing = host.querySelector('[data-image-unavailable="true"]');
    expect(missing?.textContent).toContain("Vanished shot");
    expect(missing?.textContent).toContain(t("todos.image_unavailable"));
    root.unmount();
  });
});
