import { describe, expect, it } from "vitest";

import { allUp, dimmed, inDimHours, pixelShift, SHIFT_STEP_MS } from "./burn-in";
import type { PrivateScreen, PublicScreen } from "./screens";

const SCREEN: PublicScreen = {
  display: {
    slug: "lobby",
    name: "Lobby",
    template: "overview",
    access: "public",
    theme: "dark",
    low_power: false,
    pixel_shift: true, alert: "off", alert_repeat_minutes: 0,
    dim_schedule: { start: "22:00", end: "07:00", time_zone: "Europe/Amsterdam" },
    updated_at: "2026-12-13T10:00:00Z",
  },
  status: "operational",
  groups: [
    {
      name: "",
      monitors: [
        { key: 0, name: "A", status: "up", status_since: null },
        { key: 1, name: "B", status: "maintenance", status_since: null },
        { key: 2, name: "C", status: "pending", status_since: null },
      ],
    },
  ],
  servers: [{ key: 0, name: "web-01", status: "online" }],
  incidents: [],
  maintenance: [],
};

// 23:30 in Amsterdam (UTC+1 in December).
const NIGHT = Date.parse("2026-12-13T22:30:00Z");
// 12:00 in Amsterdam.
const NOON = Date.parse("2026-12-13T11:00:00Z");

describe("pixelShift", () => {
  it("moves on both axes every step, by one pixel, within a few pixels", () => {
    const start = Date.parse("2026-12-13T10:00:00Z");
    // Two full cycles.
    for (let step = 0; step < 48; step++) {
      const a = pixelShift(start + step * SHIFT_STEP_MS);
      const b = pixelShift(start + (step + 1) * SHIFT_STEP_MS);
      expect(Math.abs(a.x - b.x)).toBe(1);
      expect(Math.abs(a.y - b.y)).toBe(1);
      expect(Math.abs(a.x)).toBeLessThanOrEqual(2);
      expect(Math.abs(a.y)).toBeLessThanOrEqual(3);
    }
  });

  it("holds still within a step, so the clock's ticks don't jitter the page", () => {
    const step = 7 * SHIFT_STEP_MS;
    expect(pixelShift(step)).toEqual(pixelShift(step + SHIFT_STEP_MS - 1));
  });

  it("reaches every row and column of its area and comes back after 24 steps", () => {
    const xs = new Set<number>();
    const ys = new Set<number>();
    for (let step = 0; step < 24; step++) {
      const { x, y } = pixelShift(step * SHIFT_STEP_MS);
      xs.add(x);
      ys.add(y);
    }
    expect([...xs].sort((a, b) => a - b)).toEqual([-2, -1, 0, 1, 2]);
    expect([...ys].sort((a, b) => a - b)).toEqual([-3, -2, -1, 0, 1, 2, 3]);
    expect(pixelShift(0)).toEqual(pixelShift(24 * SHIFT_STEP_MS));
  });
});

describe("inDimHours", () => {
  const overnight = { start: "22:00", end: "07:00", time_zone: "Europe/Amsterdam" };

  it("runs past midnight when the end comes before the start, in the schedule's time zone", () => {
    expect(inDimHours(overnight, NIGHT)).toBe(true);
    expect(inDimHours(overnight, Date.parse("2026-12-14T05:59:00Z"))).toBe(true); // 06:59
    expect(inDimHours(overnight, Date.parse("2026-12-14T06:00:00Z"))).toBe(false); // 07:00
    expect(inDimHours(overnight, Date.parse("2026-12-13T21:00:00Z"))).toBe(true); // 22:00
    expect(inDimHours(overnight, Date.parse("2026-12-13T20:59:00Z"))).toBe(false); // 21:59
    expect(inDimHours(overnight, NOON)).toBe(false);
  });

  it("follows the schedule's time zone, not the browser's", () => {
    // 23:30 in Amsterdam is 17:30 in New York.
    expect(inDimHours({ ...overnight, time_zone: "America/New_York" }, NIGHT)).toBe(false);
  });

  it("dims within a day when the start comes first", () => {
    const lunch = { start: "12:00", end: "13:00", time_zone: "Europe/Amsterdam" };
    expect(inDimHours(lunch, NOON)).toBe(true);
    expect(inDimHours(lunch, NIGHT)).toBe(false);
  });

  it("never dims without a schedule or with one it can't read", () => {
    expect(inDimHours(null, NIGHT)).toBe(false);
    expect(inDimHours({ ...overnight, time_zone: "Mars/Olympus" }, NIGHT)).toBe(false);
    expect(inDimHours({ ...overnight, end: "22:00" }, NIGHT)).toBe(false);
  });
});

describe("allUp", () => {
  it("takes maintenance and checks still to come as up", () => {
    expect(allUp(SCREEN)).toBe(true);
  });

  it("is false with a monitor down or degraded, a server offline or an open incident", () => {
    const monitor = (status: "down" | "degraded"): PublicScreen => ({ ...SCREEN, groups: [{ name: "", monitors: [{ key: 0, name: "A", status, status_since: null }] }] });
    expect(allUp(monitor("down"))).toBe(false);
    expect(allUp(monitor("degraded"))).toBe(false);
    expect(allUp({ ...SCREEN, servers: [{ key: 0, name: "web-01", status: "offline" }] })).toBe(false);
    // Even one of no impact, which leaves the overall status as it is.
    expect(
      allUp({ ...SCREEN, incidents: [{ title: "Slow logins", impact: "none", status: "investigating", started_at: "2026-12-13T22:00:00Z", update: null, monitors: [] }] }),
    ).toBe(false);
  });

  it("is false with a server past a threshold on a token display", () => {
    const withCpu = (cpu: number): PrivateScreen => ({
      ...SCREEN,
      display: { ...SCREEN.display, access: "token" },
      groups: [],
      servers: [
        {
          key: 0,
          name: "web-01",
          status: "online",
          last_seen_at: "2026-12-13T22:29:50Z",
          hostname: "",
          os: "",
          arch: "",
          latest: { checked_at: "2026-12-13T22:29:50Z", cpu_percent: cpu, load1: 0.5, memory_used_bytes: 1, memory_total_bytes: 4, uptime_seconds: 1, disks: [] },
          breaches: [],
          thresholds: { cpu_percent: 90, memory_percent: 90, swap_percent: null, disk_percent: 90, disks: [] },
          monitors: [],
        },
      ],
    });
    expect(allUp(withCpu(10))).toBe(true);
    expect(allUp(withCpu(99))).toBe(false);
  });
});

describe("dimmed", () => {
  it("dims in the dim hours while all is up and the data is current", () => {
    expect(dimmed(SCREEN, NIGHT, false)).toBe(true);
    expect(dimmed(SCREEN, NOON, false)).toBe(false);
  });

  it("stays bright with a problem or stale data", () => {
    expect(dimmed({ ...SCREEN, servers: [{ key: 0, name: "web-01", status: "offline" }] }, NIGHT, false)).toBe(false);
    expect(dimmed(SCREEN, NIGHT, true)).toBe(false);
  });
});
