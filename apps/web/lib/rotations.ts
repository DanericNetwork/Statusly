// Rotations (internal/display, rotation.go): one screen that shows several
// displays in turn, each for its own number of seconds. The admin API with
// its form schema, and what a rotation's screen reads.

import { z } from "zod";

import { request } from "./api";
import { ACCESS, nameSchema, slugSchema, type DisplayAccess, type DisplayToken } from "./displays";
import type { OverallStatus } from "./public-status";
import { isPrivate, VERSION_HEADER, withNotices, type AnyScreen } from "./screens";
import { wallStatus } from "./server-wall";
import { change } from "./session";

// Matches the backend's limits in internal/display.
export const MAX_ROTATION_DISPLAYS = 20;
export const MIN_ROTATION_SECONDS = 5;
export const MAX_ROTATION_SECONDS = 3600;
export const DEFAULT_ROTATION_SECONDS = 30;

// A display in a rotation, with how long it shows.
export type RotationItem = { display_id: number; seconds: number };

export type Rotation = {
  id: number;
  slug: string;
  name: string;
  access: DisplayAccess;
  stop_on_problem: boolean;
  created_at: string;
  updated_at: string;
  // When listed: how many displays it shows.
  displays?: number;
  // When read on its own; left out when there are none.
  items?: RotationItem[];
};

// A POST or PATCH body. A field left out keeps its value (PATCH) or gets
// its default (POST); items replace the rotation's displays.
export type RotationInput = Partial<{
  slug: string;
  name: string;
  access: DisplayAccess;
  stop_on_problem: boolean;
  items: RotationItem[];
}>;

export const newRotationSchema = z.object({ name: nameSchema, slug: slugSchema });

// What the editor's form holds; the items are edited apart from it.
export const rotationSchema = z.object({
  name: nameSchema,
  slug: slugSchema,
  access: z.enum(ACCESS),
  stop_on_problem: z.boolean(),
});
export type RotationValues = z.infer<typeof rotationSchema>;

export function rotationValuesFrom(r: Rotation): RotationValues {
  return { name: r.name, slug: r.slug, access: r.access, stop_on_problem: r.stop_on_problem };
}

export async function listRotations(): Promise<Rotation[]> {
  return (await request<{ rotations: Rotation[] }>("GET", "/api/display-rotations")).rotations;
}

export async function getRotation(id: number): Promise<Rotation> {
  return (await request<{ rotation: Rotation }>("GET", `/api/display-rotations/${id}`)).rotation;
}

// A 422 has `fields`, such as fields.slug, or "items.1.display_id" for a
// private display in a public rotation.
export async function createRotation(input: RotationInput): Promise<Rotation> {
  return (await change<{ rotation: Rotation }>("POST", "/api/display-rotations", input)).rotation;
}

export async function updateRotation(id: number, input: RotationInput): Promise<Rotation> {
  return (await change<{ rotation: Rotation }>("PATCH", `/api/display-rotations/${id}`, input)).rotation;
}

export async function deleteRotation(id: number): Promise<void> {
  await change<null>("DELETE", `/api/display-rotations/${id}`);
}

export async function listRotationTokens(id: number): Promise<DisplayToken[]> {
  return (await request<{ tokens: DisplayToken[] }>("GET", `/api/display-rotations/${id}/tokens`)).tokens;
}

export async function createRotationToken(id: number, label: string): Promise<{ token: DisplayToken; secret: string }> {
  return change<{ token: DisplayToken; secret: string }>("POST", `/api/display-rotations/${id}/tokens`, { label });
}

export async function revokeRotationToken(id: number, tokenId: number): Promise<void> {
  await change<null>("DELETE", `/api/display-rotations/${id}/tokens/${tokenId}`);
}

// The page a screen opens: a public rotation's link, or a token's.
export function publicRotationPath(slug: string): string {
  return `/rotation/${encodeURIComponent(slug)}`;
}

export function tokenRotationPath(secret: string): string {
  return `/rotation/t/${encodeURIComponent(secret)}`;
}

// What a rotation's screen reads (rotation_screen.go): the rotation, and
// each display's data as its own screen would read it.
export type RotationScreenData = {
  rotation: {
    slug: string;
    name: string;
    access: DisplayAccess;
    stop_on_problem: boolean;
    // The newest change of the rotation or one of its displays.
    updated_at: string;
  };
  screens: { seconds: number; screen: AnyScreen }[];
};

// How a screen opened its rotation.
export type RotationSource = { kind: "public"; slug: string } | { kind: "token"; token: string };

export function rotationUrl(source: RotationSource): string {
  return source.kind === "public"
    ? `/api/public/rotations/${encodeURIComponent(source.slug)}`
    : `/api/rotation-token/${encodeURIComponent(source.token)}`;
}

export function rotationEventsUrl(source: RotationSource): string {
  return `${rotationUrl(source)}/events`;
}

// A rotation streams whatever its displays say: one stream serves them
// all, so none of them reads on its own as a low-power display would.
export function asShown(data: RotationScreenData): RotationScreenData {
  return {
    ...data,
    screens: data.screens.map((s) => ({
      ...s,
      screen: withNotices({ ...s.screen, display: { ...s.screen.display, low_power: false } } as AnyScreen),
    })),
  };
}

// Reads a rotation's data in the browser with the backend's version: null
// when the rotation or the link is gone (404), or an error to retry.
export async function readRotation(
  source: RotationSource,
  signal?: AbortSignal,
): Promise<{ data: RotationScreenData; version: string } | null> {
  const res = await fetch(rotationUrl(source), { headers: { Accept: "application/json" }, cache: "no-store", signal });
  if (res.status === 404) return null;
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const data = (await res.json()) as RotationScreenData;
  return { data: asShown(data), version: res.headers.get(VERSION_HEADER) ?? "" };
}

const PROBLEM: ReadonlySet<OverallStatus> = new Set(["degraded", "partial_outage", "major_outage"]);

// Whether a display shows a problem: its banner, as its template shows it,
// is worse than operational, or a server on it is offline.
export function hasProblem(screen: AnyScreen): boolean {
  const status = screen.display.template === "server_wall" && isPrivate(screen) ? wallStatus(screen) : screen.status;
  return PROBLEM.has(status) || screen.servers.some((s) => s.status === "offline");
}

// The place of the display to show, given the one the rotation is at:
// with stop on problem, a display that shows a problem holds the screen,
// the one it is at first, else the first in order.
export function shownIndex(problems: readonly boolean[], at: number, stopOnProblem: boolean): number {
  if (!stopOnProblem || problems[at]) return at;
  const first = problems.indexOf(true);
  return first === -1 ? at : first;
}
