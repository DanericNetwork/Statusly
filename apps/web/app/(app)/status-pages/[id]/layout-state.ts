// The layout as the editor holds it: groups with a key of their own, for
// React and drag and drop, and each monitor's display name as typed ("" for
// the monitor's own name) and whether its URL shows. Every change returns a new layout.

import type { LayoutInput, PageGroup } from "@/lib/status-pages";

export type LayoutMonitor = { monitor_id: number; display_name: string; show_url: boolean; monitor_name: string };
export type LayoutGroup = { key: string; name: string; monitors: LayoutMonitor[] };
export type Layout = LayoutGroup[];

let lastKey = 0;

export function newGroupKey(): string {
  lastKey += 1;
  return `group-${lastKey}`;
}

// The layout of groups from the API. keys, when given, are kept by place,
// so a saved layout keeps its React keys.
export function toLayout(groups: PageGroup[], keys: readonly string[] = []): Layout {
  return groups.map((g, i) => ({
    key: keys[i] ?? newGroupKey(),
    name: g.name,
    monitors: g.monitors.map((m) => ({
      monitor_id: m.monitor_id,
      display_name: m.display_name ?? "",
      show_url: m.show_url ?? false,
      monitor_name: m.monitor_name,
    })),
  }));
}

// The body of PUT …/layout. An empty display name uses the monitor's own.
// show_url is sent only when on: a display's contents, edited with the same
// layout, have no such setting.
export function toLayoutInput(layout: Layout): LayoutInput {
  return layout.map((g) => ({
    name: g.name.trim(),
    monitors: g.monitors.map((m) => ({
      monitor_id: m.monitor_id,
      display_name: m.display_name.trim() || null,
      ...(m.show_url && { show_url: true }),
    })),
  }));
}

// Whether two layouts save the same.
export function sameLayout(a: Layout, b: Layout): boolean {
  return JSON.stringify(toLayoutInput(a)) === JSON.stringify(toLayoutInput(b));
}

export function monitorIds(layout: Layout): Set<number> {
  return new Set(layout.flatMap((g) => g.monitors.map((m) => m.monitor_id)));
}

// Where a monitor is: its group's index and its own, or null.
export function findMonitor(layout: Layout, monitorId: number): { group: number; index: number } | null {
  for (const [group, g] of layout.entries()) {
    const index = g.monitors.findIndex((m) => m.monitor_id === monitorId);
    if (index >= 0) return { group, index };
  }
  return null;
}

export function addGroup(layout: Layout, name = ""): Layout {
  return [...layout, { key: newGroupKey(), name, monitors: [] }];
}

export function updateGroup(layout: Layout, key: string, change: Partial<Omit<LayoutGroup, "key">>): Layout {
  return layout.map((g) => (g.key === key ? { ...g, ...change } : g));
}

export function removeGroup(layout: Layout, key: string): Layout {
  return layout.filter((g) => g.key !== key);
}

// Moves the group with key `from` to where the group with key `to` is.
export function moveGroup(layout: Layout, from: string, to: string): Layout {
  const i = layout.findIndex((g) => g.key === from);
  const j = layout.findIndex((g) => g.key === to);
  if (i < 0 || j < 0 || i === j) return layout;
  const next = layout.slice();
  next.splice(j, 0, next.splice(i, 1)[0]);
  return next;
}

// Adds monitors at the end of a group, leaving out any already on the page.
export function addMonitors(layout: Layout, key: string, monitors: readonly { id: number; name: string }[]): Layout {
  const onPage = monitorIds(layout);
  const added = monitors
    .filter((m) => !onPage.has(m.id))
    .map((m) => ({ monitor_id: m.id, display_name: "", show_url: false, monitor_name: m.name }));
  return updateGroupMonitors(layout, key, (list) => [...list, ...added]);
}

export function updateMonitor(layout: Layout, monitorId: number, displayName: string): Layout {
  return layout.map((g) =>
    g.monitors.some((m) => m.monitor_id === monitorId)
      ? { ...g, monitors: g.monitors.map((m) => (m.monitor_id === monitorId ? { ...m, display_name: displayName } : m)) }
      : g,
  );
}

// Turns a monitor's URL on the page on or off.
export function setShowURL(layout: Layout, monitorId: number, showURL: boolean): Layout {
  return layout.map((g) =>
    g.monitors.some((m) => m.monitor_id === monitorId)
      ? { ...g, monitors: g.monitors.map((m) => (m.monitor_id === monitorId ? { ...m, show_url: showURL } : m)) }
      : g,
  );
}

export function removeMonitor(layout: Layout, monitorId: number): Layout {
  return layout.map((g) =>
    g.monitors.some((m) => m.monitor_id === monitorId) ? { ...g, monitors: g.monitors.filter((m) => m.monitor_id !== monitorId) } : g,
  );
}

// Moves a monitor into the group with key `to`, at `index` there (clamped;
// at the end without one). The monitors after it move down.
export function moveMonitor(layout: Layout, monitorId: number, to: string, index?: number): Layout {
  const from = findMonitor(layout, monitorId);
  const target = layout.findIndex((g) => g.key === to);
  if (!from || target < 0) return layout;
  const monitor = layout[from.group].monitors[from.index];
  const without = layout.map((g, i) => (i === from.group ? { ...g, monitors: g.monitors.filter((_, j) => j !== from.index) } : g));
  const list = without[target].monitors;
  const at = Math.max(0, Math.min(index ?? list.length, list.length));
  if (target === from.group && at === from.index) return layout;
  return without.map((g, i) => (i === target ? { ...g, monitors: [...list.slice(0, at), monitor, ...list.slice(at)] } : g));
}

function updateGroupMonitors(layout: Layout, key: string, change: (list: LayoutMonitor[]) => LayoutMonitor[]): Layout {
  return layout.map((g) => (g.key === key ? { ...g, monitors: change(g.monitors) } : g));
}
