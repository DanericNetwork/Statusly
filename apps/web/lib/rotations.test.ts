import { describe, expect, it } from "vitest";

import { hasProblem, shownIndex } from "./rotations";
import type { PrivateScreen, PublicScreen } from "./screens";

const BASE: PublicScreen = {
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
  groups: [],
  servers: [{ key: 0, name: "web-01", status: "online" }],
  incidents: [],
  maintenance: [],
};

describe("hasProblem", () => {
  it("is a banner worse than operational, or a server offline", () => {
    expect(hasProblem(BASE)).toBe(false);
    expect(hasProblem({ ...BASE, status: "unknown" })).toBe(false);
    expect(hasProblem({ ...BASE, status: "degraded" })).toBe(true);
    expect(hasProblem({ ...BASE, status: "major_outage" })).toBe(true);
    expect(hasProblem({ ...BASE, servers: [{ key: 0, name: "web-01", status: "offline" }] })).toBe(true);
  });

  it("follows a server wall's own status", () => {
    const wall = {
      ...BASE,
      display: { ...BASE.display, template: "server_wall", access: "token" },
      status: "operational",
      servers: [],
    } as unknown as PrivateScreen;
    // No servers: unknown, which is no problem.
    expect(hasProblem(wall)).toBe(false);
  });
});

describe("shownIndex", () => {
  it("keeps the place without stop on problem or without a problem", () => {
    expect(shownIndex([false, true, false], 2, false)).toBe(2);
    expect(shownIndex([false, false, false], 1, true)).toBe(1);
  });

  it("holds on a problem: the current display first, else the first in order", () => {
    expect(shownIndex([true, true, false], 1, true)).toBe(1);
    expect(shownIndex([false, true, true], 0, true)).toBe(1);
  });
});
