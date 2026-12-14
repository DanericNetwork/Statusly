import { describe, expect, it } from "vitest";

import { diskChartPoints, diskThreshold, type DiskHistory, type ServerHistory, type ServerThresholds } from "./servers";

const THRESHOLDS: ServerThresholds = {
  cpu_percent: 90,
  memory_percent: 90,
  swap_percent: null,
  disk_percent: 85,
  load: null,
  disks: [
    { mount: "/data", percent: 95 },
    { mount: "/boot", percent: null },
  ],
};

describe("diskThreshold", () => {
  it("takes a mount's own threshold over the one for every disk", () => {
    expect(diskThreshold(THRESHOLDS, "/data")).toBe(95);
    expect(diskThreshold(THRESHOLDS, "/")).toBe(85);
  });

  it("is off for a mount set to be ignored, even with a threshold for every disk", () => {
    expect(diskThreshold(THRESHOLDS, "/boot")).toBeNull();
  });

  it("is off without thresholds or without one for every disk", () => {
    expect(diskThreshold(null, "/")).toBeNull();
    expect(diskThreshold({ ...THRESHOLDS, disk_percent: null }, "/")).toBeNull();
    expect(diskThreshold({ ...THRESHOLDS, disk_percent: null }, "/data")).toBe(95);
  });
});

function history(resolution: ServerHistory["resolution"], from: string, to: string): ServerHistory {
  return { range: resolution === "raw" ? "1h" : "7d", from, to, resolution, series: [], disks: [], interfaces: [] };
}

function disk(points: [string, number, number?][]): DiskHistory {
  return { mount: "/", points: points.map(([at, used, max]) => ({ at, used_percent: used, used_percent_max: max ?? used })) };
}

const ms = (at: string) => Date.parse(at);

describe("diskChartPoints", () => {
  it("breaks a mount's raw line where it has no samples, as while unmounted", () => {
    const h = history("raw", "2026-12-01T10:00:00Z", "2026-12-01T11:00:00Z");
    const d = disk([
      ["2026-12-01T10:00:00Z", 40],
      ["2026-12-01T10:01:00Z", 41],
      ["2026-12-01T10:21:00Z", 42],
    ]);
    expect(diskChartPoints(h, d, 60)).toEqual([
      { at: ms("2026-12-01T10:00:00Z"), used: 40, usedMax: 40 },
      { at: ms("2026-12-01T10:01:00Z"), used: 41, usedMax: 41 },
      { at: ms("2026-12-01T10:11:00Z"), used: null, usedMax: null },
      { at: ms("2026-12-01T10:21:00Z"), used: 42, usedMax: 42 },
    ]);
  });

  it("has every hour of the range for hourly buckets, empty ones null", () => {
    const h = history("hour", "2026-12-01T08:00:00Z", "2026-12-01T11:30:00Z");
    const d = disk([
      ["2026-12-01T08:00:00Z", 40, 45],
      ["2026-12-01T11:00:00Z", 50, 52],
    ]);
    expect(diskChartPoints(h, d, 60)).toEqual([
      { at: ms("2026-12-01T08:00:00Z"), used: 40, usedMax: 45 },
      { at: ms("2026-12-01T09:00:00Z"), used: null, usedMax: null },
      { at: ms("2026-12-01T10:00:00Z"), used: null, usedMax: null },
      { at: ms("2026-12-01T11:00:00Z"), used: 50, usedMax: 52 },
    ]);
  });
});
