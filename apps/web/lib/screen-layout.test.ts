import { describe, expect, it } from "vitest";

import { fitGrid, isStale, pushHistory, screenTiles, STALE_AFTER_MS } from "./screen-layout";
import { applyEvent, maintenanceActive, screenStatus, type PublicScreen } from "./screens";

const SCREEN: PublicScreen = {
  display: {
    slug: "lobby",
    name: "Lobby",
    template: "overview",
    access: "public",
    theme: "dark",
    low_power: false,
    pixel_shift: false, alert: "off", alert_repeat_minutes: 0,
    dim_schedule: null,
    updated_at: "2026-12-13T10:00:00Z",
  },
  status: "operational",
  groups: [
    {
      name: "",
      monitors: [
        { key: 0, name: "A", status: "up", status_since: null },
        { key: 1, name: "B", status: "maintenance", status_since: null },
        { key: 2, name: "C", status: "down", status_since: null },
        { key: 3, name: "D", status: "degraded", status_since: null },
        { key: 4, name: "E", status: "down", status_since: null },
      ],
    },
  ],
  servers: [
    { key: 0, name: "web-01", status: "online" },
    { key: 1, name: "web-02", status: "offline" },
  ],
  incidents: [],
  maintenance: [],
};

describe("screenTiles", () => {
  it("puts problems first, keeping the display's order within a status", () => {
    const tiles = screenTiles(SCREEN);
    expect(tiles.map((t) => t.id)).toEqual(["m2", "m4", "s1", "m3", "m1", "m0", "s0"]);
    expect(tiles.filter((t) => t.problem).map((t) => t.id)).toEqual(["m2", "m4", "s1", "m3"]);
    expect(tiles.every((t) => t.monitor === null && t.server === null)).toBe(true);
  });
});

describe("fitGrid", () => {
  it("fits every tile in the box, as big as they can be", () => {
    // 16:9 at 1080p with 12 tiles: wide tiles, no more rows than fit.
    const grid = fitGrid(12, 0, 1920, 1000);
    expect(grid.columns * grid.rows).toBeGreaterThanOrEqual(12);
    expect(grid).toEqual({ columns: 3, rows: 4 });
    // The same at 4K: the same grid, twice the size.
    expect(fitGrid(12, 0, 3840, 2000)).toEqual(grid);
  });

  it("leaves room for big tiles of 2×2 cells", () => {
    const grid = fitGrid(6, 2, 1920, 1000);
    expect(grid.columns).toBeGreaterThanOrEqual(2);
    expect(grid.columns * grid.rows).toBeGreaterThanOrEqual(6 + 8);
  });

  it("copes with nothing to show or no size yet", () => {
    expect(fitGrid(0, 0, 1920, 1080)).toEqual({ columns: 1, rows: 1 });
    expect(fitGrid(5, 0, 0, 0)).toEqual({ columns: 1, rows: 1 });
  });
});

describe("staleness and history", () => {
  it("is stale only past the threshold", () => {
    expect(isStale(0, STALE_AFTER_MS)).toBe(false);
    expect(isStale(0, STALE_AFTER_MS + 1)).toBe(true);
  });

  it("keeps at most size values per key", () => {
    let h: ReadonlyMap<number, readonly number[]> = new Map();
    for (let i = 0; i < 1000; i++) h = pushHistory(h, i % 3, i, 5);
    expect(h.size).toBe(3);
    expect(h.get(0)).toEqual([987, 990, 993, 996, 999]);
  });
});

describe("screenStatus", () => {
  it("is made worse by open incidents, as on a status page", () => {
    const up = { ...SCREEN, groups: [{ name: "", monitors: [{ key: 0, name: "A", status: "up" as const, status_since: null }] }] };
    expect(screenStatus(up)).toBe("operational");
    const incident = { title: "x", status: "investigating" as const, started_at: "", update: null, monitors: [] };
    expect(screenStatus({ ...up, incidents: [{ ...incident, impact: "minor" }] })).toBe("degraded");
    expect(screenStatus({ ...up, incidents: [{ ...incident, impact: "critical" }] })).toBe("major_outage");
    expect(screenStatus({ ...up, incidents: [{ ...incident, impact: "none" }] })).toBe("operational");
    // A monitor event keeps the incident's part.
    const withIncident = { ...up, incidents: [{ ...incident, impact: "major" as const }] };
    expect(applyEvent(withIncident, "monitor", { key: 0, status: "up", at: "" }).status).toBe("partial_outage");
  });

  it("works out maintenance in effect from its times", () => {
    const m = { title: "", description: "", starts_at: "2026-12-13T10:00:00Z", ends_at: "2026-12-13T11:00:00Z", active: false, monitors: [] };
    expect(maintenanceActive(m, Date.parse("2026-12-13T09:59:59Z"))).toBe(false);
    expect(maintenanceActive(m, Date.parse("2026-12-13T10:30:00Z"))).toBe(true);
    expect(maintenanceActive(m, Date.parse("2026-12-13T11:00:00Z"))).toBe(false);
  });
});
