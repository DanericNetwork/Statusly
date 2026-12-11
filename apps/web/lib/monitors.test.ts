import { describe, expect, it } from "vitest";

import {
  chartPoints,
  dayBar,
  locationChart,
  scaleBytes,
  serverChartPoints,
  usedPercent,
  type ServerMetrics,
  type ServerPoint,
  type Stats,
  type StatsPoint,
} from "./monitors";

function point(at: string, latency: number | null, checks = 1, up = 1): StatsPoint {
  return { at, checks, up, latency_avg_ms: latency, latency_min_ms: latency, latency_max_ms: latency, latency_p95_ms: latency };
}

function stats(resolution: Stats["resolution"], from: string, to: string, series: StatsPoint[]): Stats {
  return { range: "24h", from, to, resolution, checks: 0, up: 0, uptime: null, latency_avg_ms: null, series, locations: [] };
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

describe("locationChart", () => {
  it("draws a line per location, cut where it has a gap, on one list of points", () => {
    const st = stats("raw", "2026-12-01T00:00:00Z", "2026-12-01T12:00:00Z", []);
    st.locations = [
      // Every minute, then paused from 10:02 to 10:30.
      {
        location: "master",
        series: [point("2026-12-01T10:00:00Z", 100), point("2026-12-01T10:01:00Z", 110), point("2026-12-01T10:30:00Z", 90)],
      },
      { location: "4", series: [point("2026-12-01T10:00:30Z", 200), point("2026-12-01T10:01:30Z", 210)] },
    ];
    expect(locationChart(st, 60)).toEqual({
      points: [
        { at: ms("2026-12-01T10:00:00Z"), l0s0: 100 },
        { at: ms("2026-12-01T10:00:30Z"), l1s0: 200 },
        { at: ms("2026-12-01T10:01:00Z"), l0s0: 110 },
        { at: ms("2026-12-01T10:01:30Z"), l1s0: 210 },
        { at: ms("2026-12-01T10:30:00Z"), l0s1: 90 },
      ],
      lines: [
        { location: "master", keys: ["l0s0", "l0s1"] },
        { location: "4", keys: ["l1s0"] },
      ],
    });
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

function serverPoint(at: string, extra: Partial<ServerPoint> = {}): ServerPoint {
  return {
    at,
    samples: 1,
    cpu_percent: 20,
    cpu_percent_max: 40,
    load1: 0.5,
    memory_used_bytes: 1_000,
    memory_total_bytes: 4_000,
    swap_used_bytes: 0,
    swap_total_bytes: 0,
    disk_used_percent: 55.5,
    net_rx_bytes_per_second: 10,
    net_tx_bytes_per_second: 2,
    ...extra,
  };
}

function metrics(resolution: ServerMetrics["resolution"], from: string, to: string, series: ServerPoint[]): ServerMetrics {
  return { range: "7d", from, to, resolution, latest: null, series };
}

describe("serverChartPoints", () => {
  it("turns a bucket into percentages and rates, and fills empty buckets with gaps", () => {
    const m = metrics("hour", "2026-12-01T00:00:00Z", "2026-12-01T02:00:00Z", [
      serverPoint("2026-12-01T00:00:00Z"),
      serverPoint("2026-12-01T02:00:00Z", { memory_total_bytes: 0, disk_used_percent: null }),
    ]);
    expect(serverChartPoints(m, 60)).toEqual([
      { at: ms("2026-12-01T00:00:00Z"), cpu: 20, cpuMax: 40, memory: 25, disk: 55.5, rx: 10, tx: 2 },
      { at: ms("2026-12-01T01:00:00Z"), cpu: null, cpuMax: null, memory: null, disk: null, rx: null, tx: null },
      // No memory total and no disks: nothing to draw for them.
      { at: ms("2026-12-01T02:00:00Z"), cpu: 20, cpuMax: 40, memory: null, disk: null, rx: 10, tx: 2 },
    ]);
  });

  it("breaks a raw series where samples stopped", () => {
    const m = metrics("raw", "2026-12-01T00:00:00Z", "2026-12-01T12:00:00Z", [
      serverPoint("2026-12-01T10:00:00Z"),
      serverPoint("2026-12-01T10:30:00Z"),
    ]);
    const points = serverChartPoints(m, 60);
    expect(points.map((p) => p.at)).toEqual([ms("2026-12-01T10:00:00Z"), ms("2026-12-01T10:15:00Z"), ms("2026-12-01T10:30:00Z")]);
    expect(points[1].cpu).toBeNull();
  });
});

describe("usedPercent", () => {
  it.each([
    [1, 4, 25],
    [0, 4, 0],
    [5, 4, 100],
    [1, 0, null],
  ])("%d of %d is %s", (used, total, want) => {
    expect(usedPercent(used, total)).toBe(want);
  });
});

describe("scaleBytes", () => {
  it.each([
    [0, 0, "byte"],
    [999, 999, "byte"],
    [1_000, 1, "kilobyte"],
    [1_200_000, 1.2, "megabyte"],
    // Would read "1,000 kB" with one decimal, so it is a megabyte.
    [999_960, 0.99996, "megabyte"],
    [3.4e12, 3.4, "terabyte"],
    [5e18, 5000, "petabyte"],
    [-5, 0, "byte"],
    [Number.NaN, 0, "byte"],
  ])("%d bytes", (bytes, value, unit) => {
    const got = scaleBytes(bytes);
    expect(got.unit).toBe(unit);
    expect(got.value).toBeCloseTo(value);
  });
});
