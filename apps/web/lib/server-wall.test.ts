import { describe, expect, it } from "vitest";

import type { PrivateScreen, PrivateScreenServer } from "./screens";
import { metricLevel, wallStatus, wallTiles } from "./server-wall";

function server(key: number, over: Partial<PrivateScreenServer> = {}, cpu = 10): PrivateScreenServer {
  return {
    key,
    name: `web-${key}`,
    status: "online",
    last_seen_at: "2026-12-13T10:00:00Z",
    hostname: "",
    os: "",
    arch: "",
    latest: {
      checked_at: "2026-12-13T10:00:00Z",
      cpu_percent: cpu,
      load1: 0.5,
      memory_used_bytes: 1,
      memory_total_bytes: 4,
      uptime_seconds: 1,
      disks: [],
    },
    breaches: [],
    thresholds: { cpu_percent: 90, memory_percent: 90, swap_percent: null, disk_percent: 90, disks: [] },
    monitors: [],
    ...over,
  };
}

const wall = (...servers: PrivateScreenServer[]) => ({ servers }) as unknown as PrivateScreen;

describe("metricLevel", () => {
  it("is red past the threshold and amber close to it", () => {
    expect([80, 81, 90, 91].map((v) => metricLevel(v, 90))).toEqual(["ok", "amber", "amber", "red"]);
  });

  it("colours nothing without a threshold", () => {
    expect(metricLevel(100, null)).toBe("ok");
  });
});

describe("wallTiles", () => {
  it("moves offline servers first, then red ones; amber keeps its place", () => {
    const tiles = wallTiles(wall(server(0), server(1, {}, 85), server(2, {}, 95), server(3, { status: "offline" })));
    expect(tiles.map((t) => [t.key, t.level])).toEqual([
      [3, "red"],
      [2, "red"],
      [0, "ok"],
      [1, "amber"],
    ]);
  });

  it("does not colour an offline server's old sample", () => {
    const [tile] = wallTiles(wall(server(0, { status: "offline" }, 99)));
    expect(tile.cpu).toEqual({ percent: 99, level: "ok" });
  });

  it("shows the mount closest to trouble, by each mount's own threshold", () => {
    const disks = [
      { mount: "/", used_percent: 70 },
      { mount: "/data", used_percent: 60 },
      { mount: "/scratch", used_percent: 99 },
    ];
    const s = server(0, {
      thresholds: {
        cpu_percent: null,
        memory_percent: null,
        swap_percent: null,
        disk_percent: 90,
        disks: [
          { mount: "/data", percent: 50 },
          { mount: "/scratch", percent: null },
        ],
      },
    });
    s.latest!.disks = disks;
    expect(wallTiles(wall(s))[0].disk).toEqual({ mount: "/data", percent: 60, level: "red" });
  });

  it("counts a down monitor, a high load and a full swap as problems", () => {
    const [down] = wallTiles(wall(server(0, { monitors: [{ name: "API", status: "down" }] })));
    expect(down.level).toBe("red");
    const [loaded] = wallTiles(wall(server(0, { breaches: [{ metric: "load", value: 0.5 }] })));
    expect([loaded.level, loaded.load, loaded.swap]).toEqual(["red", 0.5, null]);
    const [swapping] = wallTiles(wall(server(0, { breaches: [{ metric: "swap", value: 85 }] })));
    expect([swapping.level, swapping.load, swapping.swap]).toEqual(["red", null, 85]);
  });
});

describe("wallStatus", () => {
  it("speaks of the servers", () => {
    const off = server(1, { status: "offline" });
    expect(wallStatus(wall())).toBe("unknown");
    expect(wallStatus(wall(server(0)))).toBe("operational");
    expect(wallStatus(wall(server(0, {}, 95)))).toBe("degraded");
    expect(wallStatus(wall(server(0), off))).toBe("partial_outage");
    expect(wallStatus(wall(off))).toBe("major_outage");
    expect(wallStatus(wall(server(0, { status: "pending", latest: null })))).toBe("unknown");
  });
});
