// The line about the hub over the Agents list (#2897): which one, in what order, what closing it remembers.
import { describe, expect, it } from "vitest";
import { dismissedHubNotices, dismissHubNotice, hubNotice, hubNoticeCandidates, hubNoticeKey, hubNoticeText, hubNoticeTitle, type HubUpdateStatus } from "./hub-update";

const hub = (o: Partial<HubUpdateStatus> = {}): HubUpdateStatus => ({
  version: "v1", build: 1, channel: "release", can_update: true, state: "idle", busy: [], auto: false, auto_notice: false, confirmed: true, ...o,
});
const newer = { version: "v2", build: 2, newer: true, bad: false };
const devLatest = { version: "web-dev-1bb7070166b2-202612120419", build: 202612120419, newer: true, bad: false };
const nextDevLatest = { version: "web-dev-9cc8080277c3-202612120930", build: 202612120930, newer: true, bad: false };

describe("hub notice", () => {
  it("says nothing without a status or with nothing to say", () => {
    expect(hubNotice(null)).toBeNull();
    expect(hubNotice(hub())).toBeNull();
    expect(hubNotice(hub({ latest: { ...newer, newer: false } }))).toBeNull();
  });

  it("puts the most pressing first", () => {
    const s = hub({ state: "rolled_back", error: "新版本没起来，已回到 v1", auto: true, auto_notice: true, latest: { ...newer, held: "x" } });
    expect(hubNoticeCandidates(s).map((n) => n.kind)).toEqual(["rolled_back", "auto_on", "available"]);
    expect(hubNoticeCandidates(hub({ state: "downloading", latest: newer })).map((n) => n.kind)).toEqual(["updating", "available"]);
  });

  it("offers a newer release only when it would not install by itself", () => {
    expect(hubNotice(hub({ latest: newer }))?.kind).toBe("available");
    expect(hubNotice(hub({ auto: true, latest: newer }))).toBeNull();
    expect(hubNotice(hub({ auto: true, latest: { ...newer, held: "需要先确认" } }))?.kind).toBe("available");
    expect(hubNotice(hub({ latest: { ...newer, bad: true } }))).toBeNull();
    expect(hubNotice(hub({ can_update: false, latest: newer }))).toBeNull();
  });

  it("tells a Docker hub about a new image", () => {
    expect(hubNotice(hub({ channel: "docker", can_update: false, latest: { ...newer, version: "0.3.1", build: 0 } }))).toEqual({ kind: "new_image", version: "0.3.1" });
  });

  it("skips what the user closed, never the lines that cannot be closed", () => {
    const s = hub({ state: "rolled_back", error: "e", latest: newer });
    expect(hubNoticeKey(hubNotice(s)!)).toBe("rolledBack:2");
    expect(hubNotice(s, ["rolledBack:2"])?.kind).toBe("available");
    expect(hubNotice(s, ["rolledBack:2", "build:2"])).toBeNull();
    expect(hubNoticeKey({ kind: "available", version: "v1.42.0-beta.1", build: 42 })).toBe("build:42");
    expect(hubNoticeKey({ kind: "auto_on" })).toBeNull();
    expect(hubNoticeKey({ kind: "updating", what: "x" })).toBeNull();
    expect(hubNoticeKey({ kind: "new_image", version: "0.3.1" })).toBe("image:0.3.1");
  });

  it("suppresses web-dev available notices per local calendar day without hiding urgent states", () => {
    const today = new Date(2026, 11, 12, 9, 30, 0);
    const laterToday = new Date(2026, 11, 12, 23, 59, 0);
    const tomorrow = new Date(2026, 11, 13, 0, 1, 0);

    const first = hubNotice(hub({ latest: devLatest }), [], today)!;
    expect(first).toEqual({ kind: "available", version: devLatest.version, build: devLatest.build });
    const dayKey = hubNoticeKey(first, today);
    expect(dayKey).toBe("webdev-day:2026-12-12");

    // Another web-dev build on the same local day stays suppressed.
    expect(hubNotice(hub({ latest: nextDevLatest }), [dayKey!], laterToday)).toBeNull();
    // Next local day resurfaces the dev update notice.
    expect(hubNotice(hub({ latest: nextDevLatest }), [dayKey!], tomorrow)).toEqual({
      kind: "available",
      version: nextDevLatest.version,
      build: nextDevLatest.build,
    });
    // Regular release/beta builds still use exact build keys and are not suppressed by webdev-day.
    expect(hubNotice(hub({ latest: newer }), [dayKey!], laterToday)).toEqual({
      kind: "available",
      version: newer.version,
      build: newer.build,
    });
    // Higher-priority updating and rolled_back notices are never suppressed by webdev-day.
    expect(hubNotice(hub({ state: "downloading", latest: nextDevLatest }), [dayKey!], laterToday)?.kind).toBe("updating");
    expect(hubNotice(hub({ state: "rolled_back", error: "回滚原因", latest: nextDevLatest }), [dayKey!], laterToday)).toEqual({
      kind: "rolled_back",
      why: "回滚原因",
      build: nextDevLatest.build,
    });
    expect(hubNoticeKey({ kind: "rolled_back", why: "回滚原因", build: nextDevLatest.build }, today)).toBe(`rolledBack:${nextDevLatest.build}`);
  });

  it("says each in concise sidebar words and preserves full details in the title", () => {
    expect(hubNoticeText(hubNotice(hub({ state: "restarting" }))!)).toBe("正在更新：正在重启，连接将短暂中断");
    expect(hubNoticeText({ kind: "rolled_back", why: "新版本没起来", build: 2 })).toBe("新版本没起来");
    expect(hubNoticeText({ kind: "auto_on" })).toBe("空闲时自动更新");
    expect(hubNoticeText({ kind: "available", version: "v2", build: 2 })).toBe("新版本 v2");
    expect(hubNoticeText({ kind: "available", version: devLatest.version, build: devLatest.build })).toBe("开发版有更新");
    expect(hubNoticeText({ kind: "new_image", version: "0.3.1" })).toBe("新镜像 0.3.1");

    expect(hubNoticeTitle({ kind: "available", version: devLatest.version, build: devLatest.build })).toBe(
      `Persona 服务器有新版本 ${devLatest.version} · 打开设置 › Persona 服务器`,
    );
    expect(hubNoticeTitle({ kind: "available", version: "v1.42.0", build: 42 })).toBe(
      "Persona 服务器有新版本 v1.42.0 · 打开设置 › Persona 服务器",
    );
    expect(hubNoticeTitle({ kind: "rolled_back", why: "新版本没起来", build: 2 })).toBe(
      "新版本没起来 · 打开设置 › Persona 服务器",
    );
    expect(hubNoticeTitle({ kind: "updating", what: "正在下载" })).toBe(
      "Persona 服务器正在更新：正在下载 · 打开设置 › Persona 服务器",
    );
    expect(hubNoticeTitle({ kind: "auto_on" })).toBe(
      "Persona 服务器会在空闲时自动更新 · 打开设置 › Persona 服务器",
    );
    expect(hubNoticeTitle({ kind: "new_image", version: "0.3.1" })).toBe(
      "Persona 服务器有新镜像 0.3.1 · 打开设置 › Persona 服务器",
    );
  });

  it("remembers the last eight it closed", () => {
    const kept = new Map<string, string>();
    const store = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v) };
    expect(dismissedHubNotices(store)).toEqual([]);
    for (let i = 0; i < 10; i++) dismissHubNotice(`build:${i}`, store);
    expect(dismissHubNotice("build:3", store)).toEqual(["build:2", "build:4", "build:5", "build:6", "build:7", "build:8", "build:9", "build:3"]);
    kept.set("persona.hubNotice.dismissed", "not json");
    expect(dismissedHubNotices(store)).toEqual([]);
  });
});
