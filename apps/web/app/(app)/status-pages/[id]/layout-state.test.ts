import { describe, expect, it } from "vitest";

import { addMonitors, moveGroup, moveMonitor, toLayout, toLayoutInput, type Layout } from "./layout-state";

function layoutOf(groups: Record<string, number[]>): Layout {
  return toLayout(
    Object.entries(groups).map(([name, ids]) => ({
      name,
      monitors: ids.map((id) => ({ monitor_id: id, display_name: null, monitor_name: `M${id}` })),
    })),
    Object.keys(groups),
  );
}

function shape(layout: Layout): Record<string, number[]> {
  return Object.fromEntries(layout.map((g) => [g.key, g.monitors.map((m) => m.monitor_id)]));
}

describe("moveMonitor", () => {
  it("moves a monitor down and up within its group", () => {
    const layout = layoutOf({ a: [1, 2, 3] });
    expect(shape(moveMonitor(layout, 1, "a", 2))).toEqual({ a: [2, 3, 1] });
    expect(shape(moveMonitor(layout, 3, "a", 0))).toEqual({ a: [3, 1, 2] });
  });

  it("moves a monitor into another group at a place, or at its end", () => {
    const layout = layoutOf({ a: [1, 2], b: [3, 4] });
    expect(shape(moveMonitor(layout, 2, "b", 1))).toEqual({ a: [1], b: [3, 2, 4] });
    expect(shape(moveMonitor(layout, 1, "b"))).toEqual({ a: [2], b: [3, 4, 1] });
  });

  it("moves a monitor into an empty group", () => {
    expect(shape(moveMonitor(layoutOf({ a: [1, 2], b: [] }), 2, "b"))).toEqual({ a: [1], b: [2] });
  });

  it("keeps the layout for a move to where the monitor is, or of an unknown monitor or group", () => {
    const layout = layoutOf({ a: [1, 2] });
    expect(moveMonitor(layout, 1, "a", 0)).toBe(layout);
    expect(moveMonitor(layout, 9, "a", 0)).toBe(layout);
    expect(moveMonitor(layout, 1, "z", 0)).toBe(layout);
  });
});

describe("moveGroup", () => {
  it("moves a group to another group's place", () => {
    const layout = layoutOf({ a: [1], b: [2], c: [3] });
    expect(moveGroup(layout, "c", "a").map((g) => g.key)).toEqual(["c", "a", "b"]);
    expect(moveGroup(layout, "a", "c").map((g) => g.key)).toEqual(["b", "c", "a"]);
  });
});

describe("addMonitors", () => {
  it("adds monitors at the end of a group, leaving out those already on the page", () => {
    const layout = addMonitors(layoutOf({ a: [1], b: [2] }), "a", [
      { id: 2, name: "M2" },
      { id: 5, name: "M5" },
    ]);
    expect(shape(layout)).toEqual({ a: [1, 5], b: [2] });
  });
});

describe("toLayoutInput", () => {
  it("trims names and sends an empty display name as null", () => {
    const layout = layoutOf({ " Websites ": [1, 2] });
    layout[0].monitors[0].display_name = "  Portal ";
    layout[0].monitors[1].display_name = "   ";
    layout[0].monitors[1].show_url = true;
    expect(toLayoutInput(layout)).toEqual([
      {
        name: "Websites",
        monitors: [
          { monitor_id: 1, display_name: "Portal" },
          { monitor_id: 2, display_name: null, show_url: true },
        ],
      },
    ]);
  });
});
