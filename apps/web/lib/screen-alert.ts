// The alert a screen plays when a monitor goes down or a server goes
// offline (display settings alert and alert_repeat_minutes). It plays once
// per new problem, so the screen remembers which problems it has alerted,
// and keeps that across reloads.

import type { DisplayAlert } from "./displays";
import type { AnyScreen } from "./screens";

// Something that is down now, with how its display alerts it.
export type Down = {
  // The same across reloads for as long as the problem lasts.
  id: string;
  kind: "monitor" | "server";
  name: string;
  alert: DisplayAlert;
  // Minutes; 0 never repeats.
  repeat: number;
  lowPower: boolean;
};

// The down monitors and offline servers of the screens a page shows: one of
// a display, all of a rotation's. Each once, with the loudest alert of the
// displays that show it.
export function downOf(screens: readonly AnyScreen[]): Down[] {
  const loudness: Record<DisplayAlert, number> = { off: 0, pulse: 1, banner: 2 };
  const found = new Map<string, Down>();
  for (const screen of screens) {
    const settings = {
      alert: screen.display.alert ?? "off",
      repeat: screen.display.alert_repeat_minutes ?? 0,
      lowPower: screen.display.low_power,
    };
    const add = (down: Pick<Down, "id" | "kind" | "name">) => {
      const other = found.get(down.id);
      if (!other || loudness[settings.alert] > loudness[other.alert]) found.set(down.id, { ...down, ...settings });
    };
    for (const m of screen.groups.flatMap((g) => g.monitors)) {
      if (m.status !== "down") continue;
      // Since when, to the second: going down again while the screen wasn't
      // looking is a new problem.
      const since = m.status_since ? Math.floor(Date.parse(m.status_since) / 1000) : "";
      add({ id: `m ${since} ${m.name}`, kind: "monitor", name: m.name });
    }
    // Keys are positions, which move when the contents change, and a server
    // has no since: its name is what stays.
    for (const s of screen.servers) {
      if (s.status === "offline") add({ id: `s ${s.name}`, kind: "server", name: s.name });
    }
  }
  return [...found.values()];
}

// When each problem that is down was last alerted (ms).
export type Alerted = Record<string, number>;

// What to play now, and what to remember. alerted is null for a screen with
// no memory yet: what is down then counts as seen, so that neither a first
// load nor a browser without storage alerts again on every reload. A problem
// that recovered is forgotten.
export function nextAlert(alerted: Alerted | null, down: readonly Down[], now: number): { alerted: Alerted; play: Down[] } {
  const next: Alerted = {};
  const play: Down[] = [];
  for (const d of down) {
    const last = alerted?.[d.id];
    const due =
      alerted !== null && d.alert !== "off" && (last === undefined || (d.repeat > 0 && now - last >= d.repeat * 60_000));
    if (due) play.push(d);
    next[d.id] = due ? now : (last ?? now);
  }
  return { alerted: next, play };
}

const storageKey = (screen: string) => `statusly.alerted.${screen}`;

export function loadAlerted(screen: string): Alerted | null {
  try {
    const value: unknown = JSON.parse(window.localStorage.getItem(storageKey(screen)) ?? "null");
    return value !== null && typeof value === "object" ? (value as Alerted) : null;
  } catch {
    return null;
  }
}

export function saveAlerted(screen: string, alerted: Alerted): void {
  try {
    window.localStorage.setItem(storageKey(screen), JSON.stringify(alerted));
  } catch {
    // Storage is full or turned off: the screen remembers until it reloads.
  }
}
