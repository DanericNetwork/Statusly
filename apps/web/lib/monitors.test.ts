import { describe, expect, it } from "vitest";

import { chartPoints, dayBar, type Stats, type StatsPoint } from "./monitors";

function point(at: string, latency: number | null, checks = 1, up = 1): StatsPoint {
  return { at, checks, up, latency_avg_ms: latency, latency_min_ms: latency, latency_max_ms: latency, latency_p95_ms: latency };
}

function stats(resolution: Stats["resolution"], from: string, to: string, series: StatsPoint[]): Stats {
  return { range: "24h", from, to, resolution, checks: 0, up: 0, uptime: null, latency_avg_ms: null, series };
}

const ms = (at: string) => Date.parse(at);

describe("chartPoints", () => {
  it("breaks a raw series where checks stopped, as while paused", () => {
    // Every minute, then paused from 10:02 to 10:30.
    const st = stats("raw", "2026-12-01T00:00:00Z", "2026-12-01T12:00:00Z", [
      point("2026-12-01T10:00:00Z", 100),
      point("2026-12-01T10:01:00Z", 110),
      point("2026-12-01T10:02:00Z", 120),
      point("2026-12-01T10:30:00Z", 90),
      point("2026-12-01T10:31:00Z", 95),
    ]);
    expect(chartPoints(st, 60)).toEqual([
      { at: ms("2026-12-01T10:00:00Z"), latency: 100 },
      { at: ms("2026-12-01T10:01:00Z"), latency: 110 },
      { at: ms("2026-12-01T10:02:00Z"), latency: 120 },
      { at: ms("2026-12-01T10:16:00Z"), latency: null },
      { at: ms("2026-12-01T10:30:00Z"), latency: 90 },
      { at: ms("2026-12-01T10:31:00Z"), latency: 95 },
    ]);
  });

  it("keeps a raw series whole while checks are at most two intervals apart", () => {
    const st = stats("raw", "2026-12-01T00:00:00Z", "2026-12-01T12:00:00Z", [
      point("2026-12-01T10:00:00Z", 100),
      point("2026-12-01T10:02:00Z", 110),
      point("2026-12-01T10:03:30Z", null), // a check without a latency
    ]);
    expect(chartPoints(st, 60).map((p) => p.latency)).toEqual([100, 110, null]);
  });

  it("has every bucket of a range, empty ones null", () => {
    const st = stats("hour", "2026-12-01T08:00:00Z", "2026-12-01T12:30:00Z", [
      point("2026-12-01T08:00:00Z", 100, 60, 60),
      point("2026-12-01T11:00:00Z", 140, 60, 60),
      point("2026-12-01T12:00:00Z", 150, 30, 30),
    ]);
    expect(chartPoints(st, 60)).toEqual([
      { at: ms("2026-12-01T08:00:00Z"), latency: 100 },
      { at: ms("2026-12-01T09:00:00Z"), latency: null },
      { at: ms("2026-12-01T10:00:00Z"), latency: null },
      { at: ms("2026-12-01T11:00:00Z"), latency: 140 },
      { at: ms("2026-12-01T12:00:00Z"), latency: 150 },
    ]);
  });

  it("steps a day at a time for daily buckets", () => {
    const st = stats("day", "2026-11-29T00:00:00Z", "2026-12-01T12:00:00Z", [point("2026-11-30T00:00:00Z", 80, 1440, 1440)]);
    expect(chartPoints(st, 60).map((p) => [new Date(p.at).toISOString(), p.latency])).toEqual([
      ["2026-11-29T00:00:00.000Z", null],
      ["2026-11-30T00:00:00.000Z", 80],
      ["2026-12-01T00:00:00.000Z", null],
    ]);
  });
});

describe("dayBar", () => {
  it("has the 90 UTC days up to today, with the checks of each", () => {
    const bar = dayBar(
      [point("2026-09-02T00:00:00Z", 10, 5, 5), point("2026-09-03T00:00:00Z", 10, 4, 3), point("2026-12-01T00:00:00Z", 10, 2, 1)],
      new Date("2026-12-01T12:00:00Z"),
    );
    expect(bar).toHaveLength(90);
    // 2026-09-02 is the 91st day back, outside the bar.
    expect(bar[0]).toEqual({ at: "2026-09-03T00:00:00.000Z", checks: 4, up: 3 });
    expect(bar[1]).toEqual({ at: "2026-09-04T00:00:00.000Z", checks: 0, up: 0 });
    expect(bar[89]).toEqual({ at: "2026-12-01T00:00:00.000Z", checks: 2, up: 1 });
  });
});
