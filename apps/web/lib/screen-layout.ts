// How the overview template lays out a screen: its tiles in order,
// problems first, and a grid that fits them all on the screen at once.
// Kept apart from the components so the rules can be tested alone.

import type { MonitorStatus } from "./monitors";
import {
  isPrivate,
  type AnyScreen,
  type PrivateScreenMonitor,
  type PrivateScreenServer,
  type PublicScreenServer,
} from "./screens";

// A tile's state: a monitor's status, or a server's as a monitor's.
export type TileStatus = MonitorStatus;

export type Tile = {
  // "m3" for the monitor with key 3, "s0" for the server with key 0.
  id: string;
  kind: "monitor" | "server";
  key: number;
  name: string;
  status: TileStatus;
  // A problem tile comes first and is bigger: a monitor that is down or
  // degraded, or a server that is offline.
  problem: boolean;
  // The details of a token display; null on a public one.
  monitor: PrivateScreenMonitor | null;
  server: PrivateScreenServer | null;
};

const SERVER_STATUS: Record<PublicScreenServer["status"], TileStatus> = { online: "up", offline: "down", pending: "pending" };

// The order of the tiles by status, the most urgent first. Tiles with the
// same status keep the display's order.
const RANK: Record<TileStatus, number> = { down: 0, degraded: 1, maintenance: 2, pending: 3, paused: 4, up: 5 };

// The tiles of a screen: its monitors, then its servers, problems first.
export function screenTiles(screen: AnyScreen): Tile[] {
  const details = isPrivate(screen);
  const tiles: Tile[] = [];
  for (const group of screen.groups) {
    for (const m of group.monitors) {
      tiles.push({
        id: `m${m.key}`,
        kind: "monitor",
        key: m.key,
        name: m.name,
        status: m.status,
        problem: m.status === "down" || m.status === "degraded",
        monitor: details ? (m as PrivateScreenMonitor) : null,
        server: null,
      });
    }
  }
  for (const s of screen.servers) {
    const status = SERVER_STATUS[s.status] ?? "pending";
    tiles.push({
      id: `s${s.key}`,
      kind: "server",
      key: s.key,
      name: s.name,
      status,
      problem: status === "down",
      monitor: null,
      server: details ? (s as PrivateScreenServer) : null,
    });
  }
  // Array.prototype.sort is stable, so the display's order holds within a
  // status.
  return tiles.sort((a, b) => (RANK[a.status] ?? 9) - (RANK[b.status] ?? 9));
}

// The wanted width of a tile to its height.
const TILE_ASPECT = 2.4;

export type Grid = { columns: number; rows: number };

// The grid that shows `small` tiles of one cell and `big` tiles of 2×2
// cells in a box of width × height with the biggest tiles: every tile on
// the screen, none scrolled away. Big tiles need two columns, so a screen
// with any has at least two.
export function fitGrid(small: number, big: number, width: number, height: number, aspect = TILE_ASPECT): Grid {
  const cells = small + 4 * big;
  if (cells === 0 || width <= 0 || height <= 0) return { columns: 1, rows: 1 };
  let best: Grid = { columns: Math.max(1, big > 0 ? 2 : 1), rows: 1 };
  let bestSize = -1;
  for (let columns = big > 0 ? 2 : 1; columns <= Math.max(cells, 2); columns++) {
    const rows = rowsFor(small, big, columns);
    // The tile's height, as wide as its aspect allows.
    const size = Math.min(width / columns / aspect, height / rows);
    if (size > bestSize) {
      bestSize = size;
      best = { columns, rows };
    }
  }
  return best;
}

// The rows a dense grid of `columns` needs: the big tiles two rows each,
// two to a pair of rows when they fit side by side, and the small tiles
// filling every cell left.
function rowsFor(small: number, big: number, columns: number): number {
  const bigPerBand = Math.max(1, Math.floor(columns / 2));
  const bands = Math.ceil(big / bigPerBand);
  const bigRows = bands * 2;
  const free = bigRows * columns - big * 4;
  const rest = Math.max(0, small - free);
  return Math.max(1, bigRows + Math.ceil(rest / columns));
}

// How old data may get before the screen marks itself stale. The stream
// pings every 25 s and a low-power screen reads every 30 s, so this is
// about three missed beats.
export const STALE_AFTER_MS = 90_000;

export function isStale(checkedAt: number, now: number): boolean {
  return now - checkedAt > STALE_AFTER_MS;
}

// A bounded history of a value per key, such as a monitor's response
// times: at most `size` values per key, the oldest dropped. It never grows
// past keys × size, however long the screen runs.
export const HISTORY_SIZE = 40;

export function pushHistory(history: ReadonlyMap<number, readonly number[]>, key: number, value: number, size = HISTORY_SIZE) {
  const next = new Map(history);
  const values = history.get(key) ?? [];
  next.set(key, values.length >= size ? [...values.slice(values.length - size + 1), value] : [...values, value]);
  return next;
}
