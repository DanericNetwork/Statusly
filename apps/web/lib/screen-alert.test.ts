import { describe, expect, it } from "vitest";

import { downOf, nextAlert, type Down } from "./screen-alert";
import type { AnyScreen } from "./screens";

function screen(
  { alert = "banner", repeat = 0, monitor = "up", server = "online" } = {},
): AnyScreen {
  return {
    display: { alert, alert_repeat_minutes: repeat, low_power: false },
    status: "operational",
    groups: [{ name: "Core", monitors: [{ key: 0, name: "API", status: monitor, status_since: "2026-01-01T10:00:00.123456Z" }] }],
    servers: [{ key: 0, name: "web-01", status: server }],
    incidents: [],
    maintenance: [],
  } as unknown as AnyScreen;
}

const DOWN: Down = { id: "s web-01", kind: "server", name: "web-01", alert: "banner", repeat: 0, lowPower: false };

describe("downOf", () => {
  it("finds down monitors and offline servers, and nothing else", () => {
    expect(downOf([screen()])).toEqual([]);
    expect(downOf([screen({ monitor: "degraded", server: "pending" })])).toEqual([]);
    expect(downOf([screen({ monitor: "down", server: "offline" })]).map((d) => d.name)).toEqual(["API", "web-01"]);
  });

  it("counts a problem on two displays once, with the louder alert", () => {
    const down = downOf([screen({ alert: "off", monitor: "down" }), screen({ alert: "pulse", monitor: "down" })]);
    expect(down).toHaveLength(1);
    expect(down[0].alert).toBe("pulse");
  });

  it("names a problem the same to the second, however precise the time", () => {
    const other = screen({ monitor: "down" });
    other.groups[0].monitors[0].status_since = "2026-01-01T10:00:00Z";
    expect(downOf([other])[0].id).toBe(downOf([screen({ monitor: "down" })])[0].id);
  });
});

describe("nextAlert", () => {
  it("plays nothing for a screen that has no memory yet", () => {
    expect(nextAlert(null, [DOWN], 1000)).toEqual({ alerted: { [DOWN.id]: 1000 }, play: [] });
  });

  it("plays a new problem once", () => {
    const first = nextAlert({}, [DOWN], 1000);
    expect(first.play).toEqual([DOWN]);
    expect(nextAlert(first.alerted, [DOWN], 10_000_000).play).toEqual([]);
  });

  it("forgets a recovered problem, so the next outage alerts again", () => {
    const gone = nextAlert({ [DOWN.id]: 1000 }, [], 2000);
    expect(gone.alerted).toEqual({});
    expect(nextAlert(gone.alerted, [DOWN], 3000).play).toEqual([DOWN]);
  });

  it("repeats every so many minutes while the problem lasts", () => {
    const down = { ...DOWN, repeat: 5 };
    expect(nextAlert({ [DOWN.id]: 0 }, [down], 299_000).play).toEqual([]);
    expect(nextAlert({ [DOWN.id]: 0 }, [down], 300_000)).toEqual({ alerted: { [DOWN.id]: 300_000 }, play: [down] });
  });

  it("remembers but plays nothing while alerts are off", () => {
    expect(nextAlert({}, [{ ...DOWN, alert: "off" }], 1000)).toEqual({ alerted: { [DOWN.id]: 1000 }, play: [] });
  });
});
