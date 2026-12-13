// Burn-in protection for a screen that shows the same page for weeks, OLED
// above all: pixel shift and the dim schedule (display settings
// pixel_shift and dim_schedule). Both follow the wall clock, so every
// screen of a display does the same and a reload changes nothing.

import type { DimSchedule } from "./displays";
import { isPrivate, type AnyScreen } from "./screens";
import { wallTiles } from "./server-wall";

// Pixel shift moves the whole page one pixel on each axis every few
// minutes. Each axis walks a triangle wave, which never stays put from one
// step to the next, so no pixel shows the same thing for longer than a
// step. The waves have different lengths, so the page wanders over a small
// area (5 by 7 pixels) rather than back and forth, and is back where it
// began after 24 steps (72 minutes).
export const SHIFT_STEP_MS = 3 * 60_000;
const SHIFT_X = [0, 1, 2, 1, 0, -1, -2, -1];
const SHIFT_Y = [0, 1, 2, 3, 2, 1, 0, -1, -2, -3, -2, -1];

// The offset in pixels at a time (ms).
export function pixelShift(now: number): { x: number; y: number } {
  const step = Math.floor(now / SHIFT_STEP_MS);
  return { x: SHIFT_X[step % SHIFT_X.length], y: SHIFT_Y[step % SHIFT_Y.length] };
}

// The time of day as minutes since midnight in a time zone, or null for a
// zone the browser doesn't know.
function minutesIn(timeZone: string, now: number): number | null {
  try {
    const parts = new Intl.DateTimeFormat("en-GB", { timeZone, hour: "2-digit", minute: "2-digit", hourCycle: "h23" }).formatToParts(now);
    const hour = Number(parts.find((p) => p.type === "hour")?.value);
    const minute = Number(parts.find((p) => p.type === "minute")?.value);
    return Number.isFinite(hour) && Number.isFinite(minute) ? hour * 60 + minute : null;
  } catch {
    return null;
  }
}

function parseClock(hhmm: string): number | null {
  const m = /^(\d{2}):(\d{2})$/.exec(hhmm);
  return m ? Number(m[1]) * 60 + Number(m[2]) : null;
}

// Whether a time (ms) falls in the schedule's hours, in its time zone: from
// the start up to the end, past midnight when the end comes before the
// start.
export function inDimHours(schedule: DimSchedule | null, now: number): boolean {
  if (!schedule) return false;
  const start = parseClock(schedule.start);
  const end = parseClock(schedule.end);
  const at = minutesIn(schedule.time_zone, now);
  if (start === null || end === null || at === null || start === end) return false;
  return start < end ? at >= start && at < end : at >= start || at < end;
}

// Whether everything on the screen is up: no open incident, no monitor
// down or degraded, no server offline and, on a token display, no server in
// the red (a metric past its threshold or a monitor on it down).
// Maintenance and checks still to come are no problem.
export function allUp(screen: AnyScreen): boolean {
  if (screen.incidents.length > 0) return false;
  if (screen.groups.some((g) => g.monitors.some((m) => m.status === "down" || m.status === "degraded"))) return false;
  if (screen.servers.some((s) => s.status === "offline")) return false;
  if (isPrivate(screen) && wallTiles(screen).some((t) => t.level === "red")) return false;
  return true;
}

// Whether the screen dims now: in its dim hours, only while everything is
// up and the data is current. A new problem, or data the screen can no
// longer vouch for, brightens it at once.
export function dimmed(screen: AnyScreen, now: number, stale: boolean): boolean {
  return !stale && inDimHours(screen.display.dim_schedule, now) && allUp(screen);
}
