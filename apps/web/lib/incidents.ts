// The incidents API (internal/incident): the typed client, its types, and
// the form schemas. Incidents are written by hand; Statusly never opens one
// itself. Schema messages are keys under "FormErrors" in the message files.

import { z } from "zod";

import { request } from "./api";
import { change } from "./session";

export const IMPACTS = ["none", "minor", "major", "critical"] as const;
export type Impact = (typeof IMPACTS)[number];

// The order an incident usually goes through. Its status is the status of
// its newest update, so posting a "resolved" update resolves it.
export const STATUSES = ["investigating", "identified", "monitoring", "resolved"] as const;
export type IncidentStatus = (typeof STATUSES)[number];

// Matches the backend's limits in internal/incident.
export const MAX_TITLE_LENGTH = 200;
export const MAX_MESSAGE_LENGTH = 10_000;
export const MAX_MONITORS = 200;
export const MAX_STATUS_PAGES = 200;

// An incident in the list: no updates. monitors are sorted by name, status
// pages by title. resolved_at is set while the newest update is "resolved".
export type Incident = {
  id: number;
  title: string;
  impact: Impact;
  status: IncidentStatus;
  started_at: string;
  resolved_at: string | null;
  created_at: string;
  updated_at: string;
  monitors: { id: number; name: string }[];
  status_pages: { id: number; title: string; slug: string }[];
};

// One post on an incident's timeline. The message is Markdown. author is
// null once the account that wrote it is gone.
export type IncidentUpdate = {
  id: number;
  status: IncidentStatus;
  message: string;
  author: { id: number; email: string } | null;
  created_at: string;
  updated_at: string;
};

// An incident with its updates, oldest first.
export type IncidentDetail = Incident & { updates: IncidentUpdate[] };

// A POST body. The message becomes the first update. started_at is RFC 3339
// and defaults to now; status defaults to "investigating".
export type NewIncidentInput = {
  title: string;
  impact: Impact;
  message: string;
  status?: IncidentStatus;
  started_at?: string;
  monitor_ids?: number[];
  status_page_ids?: number[];
};

// A PATCH body: a field left out keeps its value. The status isn't here; it
// follows the updates.
export type IncidentInput = Partial<{
  title: string;
  impact: Impact;
  started_at: string;
  monitor_ids: number[];
  status_page_ids: number[];
}>;

export type UpdateInput = { status: IncidentStatus; message: string };

// A date and time as a datetime-local input holds it, in the browser's time
// zone and to the minute, such as "2026-12-01T09:00".
export function toLocalInput(iso: string): string {
  const d = new Date(iso);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

// The RFC 3339 time of a datetime-local value.
export function fromLocalInput(value: string): string {
  return new Date(value).toISOString();
}

const title = z.string().trim().min(1, "titleRequired").max(MAX_TITLE_LENGTH, "incidentTitleTooLong");
const message = z.string().trim().min(1, "messageRequired").max(MAX_MESSAGE_LENGTH, "messageTooLong");
const monitorIds = z.array(z.number().int()).max(MAX_MONITORS, "tooManyMonitors");
const statusPageIds = z.array(z.number().int()).max(MAX_STATUS_PAGES, "tooManyStatusPages");

// A datetime-local value that isn't in the future.
const startedAt = z
  .string()
  .refine((v) => !Number.isNaN(Date.parse(v)), "startedAtInvalid")
  .refine((v) => Date.parse(v) <= Date.now(), "startedInFuture");

// A new incident. An empty start means now.
export const newIncidentSchema = z.object({
  title,
  impact: z.enum(IMPACTS),
  message,
  started_at: z.union([z.literal(""), startedAt]),
  monitor_ids: monitorIds,
  status_page_ids: statusPageIds,
});

export type NewIncidentValues = z.infer<typeof newIncidentSchema>;

// The details of an incident; its updates are edited one by one.
export const incidentSchema = z.object({
  title,
  impact: z.enum(IMPACTS),
  started_at: startedAt,
  monitor_ids: monitorIds,
  status_page_ids: statusPageIds,
});

export type IncidentValues = z.infer<typeof incidentSchema>;

export function valuesFrom(incident: Incident): IncidentValues {
  return {
    title: incident.title,
    impact: incident.impact,
    started_at: toLocalInput(incident.started_at),
    monitor_ids: incident.monitors.map((m) => m.id),
    status_page_ids: incident.status_pages.map((p) => p.id),
  };
}

export const updateSchema = z.object({ status: z.enum(STATUSES), message });

export type UpdateValues = z.infer<typeof updateSchema>;

// Open incidents first (newest started first), then resolved ones (newest
// resolved first).
export async function listIncidents(): Promise<Incident[]> {
  return (await request<{ incidents: Incident[] }>("GET", "/api/incidents")).incidents;
}

export async function getIncident(id: number): Promise<IncidentDetail> {
  return (await request<{ incident: IncidentDetail }>("GET", `/api/incidents/${id}`)).incident;
}

// A 422 has `fields` keyed by the body's field names.
export async function createIncident(input: NewIncidentInput): Promise<IncidentDetail> {
  return (await change<{ incident: IncidentDetail }>("POST", "/api/incidents", input)).incident;
}

export async function updateIncident(id: number, input: IncidentInput): Promise<IncidentDetail> {
  return (await change<{ incident: IncidentDetail }>("PATCH", `/api/incidents/${id}`, input)).incident;
}

export async function deleteIncident(id: number): Promise<void> {
  await change<null>("DELETE", `/api/incidents/${id}`);
}

export async function postUpdate(id: number, input: UpdateInput): Promise<IncidentDetail> {
  return (await change<{ incident: IncidentDetail }>("POST", `/api/incidents/${id}/updates`, input)).incident;
}

export async function editUpdate(id: number, updateId: number, input: Partial<UpdateInput>): Promise<IncidentDetail> {
  return (await change<{ incident: IncidentDetail }>("PATCH", `/api/incidents/${id}/updates/${updateId}`, input)).incident;
}

// Deleting the only update answers 409 with the code "last_update".
export async function deleteUpdate(id: number, updateId: number): Promise<IncidentDetail> {
  return (await change<{ incident: IncidentDetail }>("DELETE", `/api/incidents/${id}/updates/${updateId}`)).incident;
}
