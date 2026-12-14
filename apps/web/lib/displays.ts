// The displays API (internal/display): the typed client, its types, and the
// form schemas of the displays pages. Schema messages are keys under
// "FormErrors" in the message files.

import { z } from "zod";

import { request } from "./api";
import { change } from "./session";
import type { LayoutInput, PageGroup } from "./status-pages";

// The backend's display.Templates, the default first, with what each one
// shows. A template gets both monitors and servers; the editor offers only
// what it shows.
export const TEMPLATES = ["overview", "server_wall", "incident_focus"] as const;
export type DisplayTemplate = (typeof TEMPLATES)[number];

export const TEMPLATE_CONTENTS: Record<DisplayTemplate, { monitors: boolean; servers: boolean }> = {
  overview: { monitors: true, servers: true },
  server_wall: { monitors: false, servers: true },
  incident_focus: { monitors: true, servers: false },
};

// What a template shows; an unknown one (from a newer backend) shows both.
export function templateContents(template: string): { monitors: boolean; servers: boolean } {
  return (TEMPLATE_CONTENTS as Record<string, { monitors: boolean; servers: boolean }>)[template] ?? { monitors: true, servers: true };
}

export const ACCESS = ["token", "public"] as const;
export type DisplayAccess = (typeof ACCESS)[number];

export const DISPLAY_THEMES = ["dark", "light"] as const;
// How a display draws attention to a new outage.
export const DISPLAY_ALERTS = ["off", "pulse", "banner"] as const;
export type DisplayAlert = (typeof DISPLAY_ALERTS)[number];
// The repeat intervals the editor offers, in minutes; 0 never repeats.
export const ALERT_REPEATS = [0, 1, 5, 15, 30, 60];
export type DisplayTheme = (typeof DISPLAY_THEMES)[number];

// Matches the backend's limits in internal/display.
export const MAX_SLUG_LENGTH = 64;
export const MAX_NAME_LENGTH = 100;
export const MAX_DISPLAY_SERVERS = 100;

// When a display dims: times of day as HH:MM in time_zone. An end before
// the start runs past midnight.
export type DimSchedule = { start: string; end: string; time_zone: string };

export type Display = {
  id: number;
  slug: string;
  name: string;
  template: string;
  access: DisplayAccess;
  theme: DisplayTheme;
  low_power: boolean;
  pixel_shift: boolean;
  alert: DisplayAlert;
  // 0 never repeats.
  alert_repeat_minutes: number;
  /** null when the display never dims. */
  dim_schedule: DimSchedule | null;
  created_at: string;
  updated_at: string;
};

// A server on a display.
export type DisplayServer = { agent_id: number; agent_name: string };

export type DisplayContents = { groups: PageGroup[]; servers: DisplayServer[] };

// A POST or PATCH body. A field left out keeps its value (PATCH) or gets
// its default (POST); dim_schedule null turns dimming off.
export type DisplayInput = Partial<{
  slug: string;
  name: string;
  template: string;
  access: DisplayAccess;
  theme: DisplayTheme;
  low_power: boolean;
  pixel_shift: boolean;
  alert: DisplayAlert;
  // 0 never repeats.
  alert_repeat_minutes: number;
  dim_schedule: DimSchedule | null;
}>;

// The body of PUT …/contents: every group with its monitors, and every
// server, in order.
export type ContentsInput = { groups: LayoutInput; servers: { agent_id: number }[] };

const SLUG_PATTERN = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;
const CLOCK_PATTERN = /^([01]\d|2[0-3]):[0-5]\d$/;

const slug = z
  .string()
  .trim()
  .toLowerCase()
  .min(1, "slugRequired")
  .max(MAX_SLUG_LENGTH, "slugTooLong")
  .regex(SLUG_PATTERN, "slugInvalid")
  // The start of the screen links' path, /display/t/<token>.
  .refine((s) => s !== "t", "slugReserved");

const name = z.string().trim().min(1, "displayNameRequired").max(MAX_NAME_LENGTH, "displayNameTooLong");

// A display's or a rotation's address and name, for the rotations' forms.
export { name as nameSchema, slug as slugSchema };

// A new display: what it needs to exist, and its template. The rest has
// defaults and is set in the editor.
export const newDisplaySchema = z.object({ name, slug, template: z.string() });

// Every setting the editor's form holds. The dim schedule is flat here, so
// each part is a field of its own; dim off ignores the rest.
export const displaySchema = z
  .object({
    name,
    slug,
    template: z.string(),
    access: z.enum(ACCESS),
    theme: z.enum(DISPLAY_THEMES),
    low_power: z.boolean(),
    pixel_shift: z.boolean(),
    alert: z.enum(DISPLAY_ALERTS),
    // A number of minutes, as the select holds it.
    alert_repeat_minutes: z.string(),
    dim: z.boolean(),
    dim_start: z.string(),
    dim_end: z.string(),
    dim_time_zone: z.string(),
  })
  .superRefine((v, ctx) => {
    // The server wall shows internal metrics.
    if (v.template === "server_wall" && v.access === "public") {
      ctx.addIssue({ code: "custom", path: ["template"], message: "templateNeedsToken" });
    }
    if (!v.dim) return;
    if (!CLOCK_PATTERN.test(v.dim_start)) ctx.addIssue({ code: "custom", path: ["dim_start"], message: "dimTimeInvalid" });
    if (!CLOCK_PATTERN.test(v.dim_end)) ctx.addIssue({ code: "custom", path: ["dim_end"], message: "dimTimeInvalid" });
    else if (v.dim_end === v.dim_start) ctx.addIssue({ code: "custom", path: ["dim_end"], message: "dimSameTime" });
    if (v.dim_time_zone === "") ctx.addIssue({ code: "custom", path: ["dim_time_zone"], message: "timeZoneRequired" });
  });

export type DisplayValues = z.infer<typeof displaySchema>;

// The backend's field names for the flat form fields, to put its field
// errors on them.
export const SERVER_FIELDS: Record<string, keyof DisplayValues> = {
  name: "name",
  slug: "slug",
  template: "template",
  access: "access",
  theme: "theme",
  low_power: "low_power",
  pixel_shift: "pixel_shift",
  alert: "alert",
  alert_repeat_minutes: "alert_repeat_minutes",
  "dim_schedule.start": "dim_start",
  "dim_schedule.end": "dim_end",
  "dim_schedule.time_zone": "dim_time_zone",
};

// The browser's time zone, the default for a new dim schedule.
export function browserTimeZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
}

export function valuesFrom(display: Display): DisplayValues {
  const dim = display.dim_schedule;
  return {
    name: display.name,
    slug: display.slug,
    template: display.template,
    access: display.access,
    theme: display.theme,
    low_power: display.low_power,
    pixel_shift: display.pixel_shift,
    alert: display.alert,
    alert_repeat_minutes: String(display.alert_repeat_minutes),
    dim: dim !== null,
    dim_start: dim?.start ?? "22:00",
    dim_end: dim?.end ?? "07:00",
    dim_time_zone: dim?.time_zone ?? browserTimeZone(),
  };
}

// The PATCH body for the form's values.
export function inputFrom(v: DisplayValues): DisplayInput {
  return {
    name: v.name.trim(),
    slug: v.slug.trim().toLowerCase(),
    template: v.template,
    access: v.access,
    theme: v.theme,
    low_power: v.low_power,
    pixel_shift: v.pixel_shift,
    alert: v.alert,
    alert_repeat_minutes: Number(v.alert_repeat_minutes),
    dim_schedule: v.dim ? { start: v.dim_start, end: v.dim_end, time_zone: v.dim_time_zone } : null,
  };
}

// A slug made from a name, as for status pages.
export { slugify } from "./status-pages";

export async function listDisplays(): Promise<Display[]> {
  return (await request<{ displays: Display[] }>("GET", "/api/displays")).displays;
}

export async function getDisplay(id: number): Promise<{ display: Display } & DisplayContents> {
  return request<{ display: Display } & DisplayContents>("GET", `/api/displays/${id}`);
}

// A 422 has `fields`, such as fields.slug for an address another display
// uses.
export async function createDisplay(input: DisplayInput): Promise<Display> {
  return (await change<{ display: Display }>("POST", "/api/displays", input)).display;
}

export async function updateDisplay(id: number, input: DisplayInput): Promise<Display> {
  return (await change<{ display: Display }>("PATCH", `/api/displays/${id}`, input)).display;
}

export async function deleteDisplay(id: number): Promise<void> {
  await change<null>("DELETE", `/api/displays/${id}`);
}

// Replaces the whole contents. A 422 names problems by place, such as
// "groups.1.monitors.0.monitor_id" or "servers.2.agent_id".
export async function saveContents(id: number, contents: ContentsInput): Promise<DisplayContents> {
  return change<DisplayContents>("PUT", `/api/displays/${id}/contents`, contents);
}

// A display token as the admin API shows it: never the token itself, which
// is only shown once, when it is made. last_used_at is null before its
// first use, and is kept to the minute or so.
export type DisplayToken = { id: number; label: string; created_at: string; last_used_at: string | null };

// Matches the backend's token limits in internal/display.
export const MAX_TOKENS = 50;
export const MAX_TOKEN_LABEL_LENGTH = 100;

export async function listDisplayTokens(id: number): Promise<DisplayToken[]> {
  return (await request<{ tokens: DisplayToken[] }>("GET", `/api/displays/${id}/tokens`)).tokens;
}

// Makes a token. secret is the token itself, the only time it is shown. A
// 422 has fields.label; a 409 means the display has MAX_TOKENS already.
export async function createDisplayToken(id: number, label: string): Promise<{ token: DisplayToken; secret: string }> {
  return change<{ token: DisplayToken; secret: string }>("POST", `/api/displays/${id}/tokens`, { label });
}

// Revokes a token: screens that use it stop at once.
export async function revokeDisplayToken(id: number, tokenId: number): Promise<void> {
  await change<null>("DELETE", `/api/displays/${id}/tokens/${tokenId}`);
}

// The page a screen opens: a public display's link, or a token's.
export function publicDisplayPath(slug: string): string {
  return `/display/${encodeURIComponent(slug)}`;
}

export function tokenDisplayPath(secret: string): string {
  return `/display/t/${encodeURIComponent(secret)}`;
}
