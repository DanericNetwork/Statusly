// The maintenance windows API (internal/maintenance): the typed client, its
// types, the editor's form schema and the helpers that turn the form into a
// request body. Schema messages are keys under "FormErrors" in the message
// files.

import { z } from "zod";

import { request } from "./api";
import { change } from "./session";

export type Recurrence = "once" | "daily" | "weekly" | "monthly";
export const RECURRENCES: readonly Recurrence[] = ["once", "daily", "weekly", "monthly"];

export type WindowState = "active" | "upcoming" | "past" | "disabled";

// One stretch of maintenance, as instants (RFC 3339).
export type Occurrence = { starts_at: string; ends_at: string };

// The place monitors run from: "master" is this server, anything else an
// agent's id.
export const MASTER = "master";
export type MaintenanceLocation = { location: string; monitors: number };

// A window as the API returns it. starts_at and ends_at are wall times in
// time_zone ("YYYY-MM-DDTHH:MM", no offset): for a recurring window, the
// first day it runs and its time of day.
export type MaintenanceWindow = {
  id: number;
  title: string;
  description: string;
  recurrence: Recurrence;
  starts_at: string;
  ends_at: string;
  duration_minutes: number;
  /** Weekly only, 0 = Sunday. */
  weekdays: number[];
  /** Monthly only; 31 is the last day of a shorter month. */
  day_of_month: number | null;
  time_zone: string;
  enabled: boolean;
  notify: boolean;
  monitor_ids: number[];
  locations: string[];
  state: WindowState;
  /** The occurrence in effect now. */
  current: Occurrence | null;
  /** The next occurrence that hasn't started. */
  next: Occurrence | null;
  created_at: string;
  updated_at: string;
};

// A POST body, and a PATCH body; a PATCH may leave fields out. A window has
// either duration_minutes or ends_at.
export type MaintenanceInput = {
  title: string;
  description: string;
  recurrence: Recurrence;
  starts_at: string;
  duration_minutes?: number;
  ends_at?: string;
  weekdays: number[];
  day_of_month: number | null;
  time_zone: string;
  enabled: boolean;
  notify: boolean;
  monitor_ids: number[];
  locations: string[];
};

export type MaintenanceList = { windows: MaintenanceWindow[]; locations: MaintenanceLocation[] };

export const maintenanceApi = {
  async list(): Promise<MaintenanceList> {
    return request<MaintenanceList>("GET", "/api/maintenance");
  },
  async get(id: number): Promise<MaintenanceWindow> {
    return (await request<{ window: MaintenanceWindow }>("GET", `/api/maintenance/${id}`)).window;
  },
  // A 422 has `fields`.
  async create(input: MaintenanceInput): Promise<MaintenanceWindow> {
    return (await change<{ window: MaintenanceWindow }>("POST", "/api/maintenance", input)).window;
  },
  async update(id: number, input: Partial<MaintenanceInput>): Promise<MaintenanceWindow> {
    return (await change<{ window: MaintenanceWindow }>("PATCH", `/api/maintenance/${id}`, input)).window;
  },
  async remove(id: number): Promise<void> {
    await change<null>("DELETE", `/api/maintenance/${id}`);
  },
  // Ends the occurrence in effect now; a recurring window keeps its later
  // ones. 409 with code "not_active" when none is in effect.
  async endNow(id: number): Promise<MaintenanceWindow> {
    return (await change<{ window: MaintenanceWindow }>("POST", `/api/maintenance/${id}/end-now`)).window;
  },
};

// The list page's groups. A disabled window sits with the upcoming ones.
export type WindowGroups = { active: MaintenanceWindow[]; upcoming: MaintenanceWindow[]; past: MaintenanceWindow[] };

export function groupWindows(windows: readonly MaintenanceWindow[]): WindowGroups {
  const groups: WindowGroups = { active: [], upcoming: [], past: [] };
  for (const w of windows) {
    if (w.state === "active") groups.active.push(w);
    else if (w.state === "past") groups.past.push(w);
    else groups.upcoming.push(w);
  }
  return groups;
}

// Matches the backend's limits in internal/maintenance.
const MAX_TITLE_LENGTH = 100;
const MAX_DESCRIPTION_LENGTH = 1000;
export const MAX_DURATION: Record<Recurrence, number> = { once: 44640, daily: 1440, weekly: 10080, monthly: 40320 };

const DATE = /^\d{4}-\d{2}-\d{2}$/;
const TIME = /^\d{2}:\d{2}$/;
const DATETIME = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}$/;

// The editor's values. A once window has a start and an end; a recurring
// one a start date, a time of day and a duration. Weekdays are strings, as
// the toggle group gives them.
export const maintenanceSchema = z
  .object({
    title: z.string().trim().min(1, "maintenanceTitleRequired").max(MAX_TITLE_LENGTH, "maintenanceTitleTooLong"),
    description: z.string().max(MAX_DESCRIPTION_LENGTH, "maintenanceDescriptionTooLong"),
    recurrence: z.enum(["once", "daily", "weekly", "monthly"]),
    starts_at: z.string(),
    ends_at: z.string(),
    start_date: z.string(),
    start_time: z.string(),
    duration_minutes: z.number(),
    weekdays: z.array(z.string()),
    day_of_month: z.number(),
    time_zone: z.string().min(1, "timeZoneRequired"),
    enabled: z.boolean(),
    notify: z.boolean(),
    monitor_ids: z.array(z.number().int()),
    locations: z.array(z.string()),
  })
  .superRefine((v, ctx) => {
    const issue = (path: string, message: string) => ctx.addIssue({ code: "custom", message, path: [path] });
    if (v.recurrence === "once") {
      if (!DATETIME.test(v.starts_at)) issue("starts_at", "maintenanceStartRequired");
      if (!DATETIME.test(v.ends_at)) issue("ends_at", "maintenanceEndRequired");
      else if (DATETIME.test(v.starts_at) && v.ends_at <= v.starts_at) issue("ends_at", "maintenanceEndBeforeStart");
    } else {
      if (!DATE.test(v.start_date)) issue("start_date", "maintenanceStartRequired");
      if (!TIME.test(v.start_time)) issue("start_time", "maintenanceTimeRequired");
      const max = MAX_DURATION[v.recurrence];
      if (!Number.isInteger(v.duration_minutes) || v.duration_minutes < 1 || v.duration_minutes > max) {
        issue("duration_minutes", "maintenanceDurationRange");
      }
    }
    if (v.recurrence === "weekly" && v.weekdays.length === 0) issue("weekdays", "maintenanceWeekdaysRequired");
    if (v.recurrence === "monthly" && (!Number.isInteger(v.day_of_month) || v.day_of_month < 1 || v.day_of_month > 31)) {
      issue("day_of_month", "maintenanceDayOfMonthRange");
    }
    if (v.monitor_ids.length === 0 && v.locations.length === 0) issue("monitor_ids", "maintenanceCoverageRequired");
  });

export type MaintenanceValues = z.infer<typeof maintenanceSchema>;

function pad(n: number): string {
  return String(n).padStart(2, "0");
}

// A Date's wall time in the browser's zone, as "YYYY-MM-DDTHH:MM".
function localDateTime(d: Date): string {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

// The form for a window, or for a new one: once, from the next full hour
// for an hour, in the browser's zone.
export function initialValues(window: MaintenanceWindow | null, now: Date = new Date()): MaintenanceValues {
  if (window) {
    return {
      title: window.title,
      description: window.description,
      recurrence: window.recurrence,
      starts_at: window.starts_at,
      ends_at: window.ends_at,
      start_date: window.starts_at.slice(0, 10),
      start_time: window.starts_at.slice(11, 16),
      duration_minutes: window.duration_minutes,
      weekdays: window.weekdays.map(String),
      day_of_month: window.day_of_month ?? Number(window.starts_at.slice(8, 10)),
      time_zone: window.time_zone,
      enabled: window.enabled,
      notify: window.notify,
      monitor_ids: window.monitor_ids,
      locations: window.locations,
    };
  }
  const start = new Date(now);
  start.setMinutes(0, 0, 0);
  start.setHours(start.getHours() + 1);
  const end = new Date(start.getTime() + 60 * 60 * 1000);
  const startsAt = localDateTime(start);
  return {
    title: "",
    description: "",
    recurrence: "once",
    starts_at: startsAt,
    ends_at: localDateTime(end),
    start_date: startsAt.slice(0, 10),
    start_time: startsAt.slice(11, 16),
    duration_minutes: 60,
    weekdays: [],
    day_of_month: start.getDate(),
    time_zone: Intl.DateTimeFormat().resolvedOptions().timeZone,
    enabled: true,
    notify: false,
    monitor_ids: [],
    locations: [],
  };
}

// The request body for the form: a once window by its start and end, a
// recurring one by its first day, time of day and duration.
export function toInput(v: MaintenanceValues): MaintenanceInput {
  const common = {
    title: v.title.trim(),
    description: v.description,
    recurrence: v.recurrence,
    time_zone: v.time_zone,
    enabled: v.enabled,
    notify: v.notify,
    monitor_ids: v.monitor_ids,
    locations: v.locations,
  };
  if (v.recurrence === "once") {
    return { ...common, starts_at: v.starts_at, ends_at: v.ends_at, weekdays: [], day_of_month: null };
  }
  return {
    ...common,
    starts_at: `${v.start_date}T${v.start_time}`,
    duration_minutes: v.duration_minutes,
    weekdays: v.recurrence === "weekly" ? v.weekdays.map(Number).sort((a, b) => a - b) : [],
    day_of_month: v.recurrence === "monthly" ? v.day_of_month : null,
  };
}

// The form field a backend field error belongs on, which follows the
// recurrence: a recurring window has no end of its own, a once window no
// duration.
export function formField(field: string, recurrence: Recurrence): keyof MaintenanceValues | undefined {
  const once = recurrence === "once";
  switch (field) {
    case "starts_at":
      return once ? "starts_at" : "start_date";
    case "ends_at":
    case "duration_minutes":
      return once ? "ends_at" : "duration_minutes";
    case "title":
    case "description":
    case "recurrence":
    case "weekdays":
    case "day_of_month":
    case "time_zone":
    case "monitor_ids":
    case "locations":
      return field;
    default:
      return undefined;
  }
}
