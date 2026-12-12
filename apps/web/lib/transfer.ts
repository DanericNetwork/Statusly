// The admin transfer page (internal/transfer). An export is one file with
// the whole instance, encrypted with a passphrase.
//
// The download is a plain form post into a hidden frame, not a fetch: the
// browser then saves the file to disk as it streams in, so a big export
// never sits in the page's memory.

import { z } from "zod";

import { request } from "./api";
import { change, csrfToken } from "./session";
import type { SettingInfo, SettingValue } from "./settings";

export const EXPORT_URL = "/api/admin/transfer/export";

// An export file's extension (transfer.Extension).
export const EXTENSION = ".statusly";

// The shortest passphrase the backend takes (transfer.MinPassphrase).
export const MIN_PASSPHRASE_LENGTH = 12;

export const exportSchema = z
  .object({
    passphrase: z.string().min(1, "passphraseRequired").refine((v) => [...v].length >= MIN_PASSPHRASE_LENGTH, "passphraseTooShort"),
    passphrase_confirm: z.string(),
    history: z.boolean(),
  })
  .refine((v) => v.passphrase === v.passphrase_confirm, { message: "passphrasesDiffer", path: ["passphrase_confirm"] });

export type ExportInput = z.infer<typeof exportSchema>;

const FRAME_NAME = "statusly-export-download";

function downloadFrame(): HTMLIFrameElement {
  const found = document.querySelector<HTMLIFrameElement>(`iframe[name="${FRAME_NAME}"]`);
  if (found) return found;
  const frame = document.createElement("iframe");
  frame.name = FRAME_NAME;
  frame.title = FRAME_NAME;
  frame.hidden = true;
  document.body.append(frame);
  return frame;
}

// Starts the download. The browser shows its progress; the page can't.
export async function startExport({ passphrase, history }: ExportInput): Promise<void> {
  const token = await csrfToken();
  const frame = downloadFrame();
  const form = document.createElement("form");
  form.method = "post";
  form.action = EXPORT_URL;
  form.target = frame.name;
  form.hidden = true;
  const fields: Record<string, string> = { passphrase, csrf_token: token };
  if (history) fields.history = "1";
  for (const [name, value] of Object.entries(fields)) {
    const input = document.createElement("input");
    input.type = "hidden";
    input.name = name;
    input.value = value;
    form.append(input);
  }
  document.body.append(form);
  try {
    form.submit();
  } finally {
    form.remove();
  }
}

// A direct transfer to a new server (internal/transfer/send.go): this server
// makes a one-time transfer code, and the new server's setup wizard pulls
// everything with it.
export const CODE_URL = "/api/admin/transfer/code";

export type TransferCodeState = "none" | "ready" | "expired" | "sending" | "waiting" | "done" | "failed";

export type TransferCodeStatus = {
  state: TransferCodeState;
  // The code itself, only in the answer that made it.
  code?: string;
  created_at?: string;
  expires_at?: string;
  started_at?: string;
  sent_at?: string;
  // When move mode ends by itself, unless the new server reports success.
  deadline?: string;
  sent_bytes?: number;
  new_url?: string;
  // Set when new_url is this server's own URL: the move kept the domain.
  same_url?: boolean;
  error?: string;
};

export function getTransferCode(): Promise<TransferCodeStatus> {
  return request<TransferCodeStatus>("GET", CODE_URL);
}

export function createTransferCode(): Promise<TransferCodeStatus> {
  return change<TransferCodeStatus>("POST", CODE_URL);
}

// Discards the code, or cancels the transfer under way.
export function discardTransferCode(): Promise<TransferCodeStatus> {
  return change<TransferCodeStatus>("DELETE", CODE_URL);
}

// Whether a transfer runs and the page should keep polling.
export function transferRunning(status: TransferCodeStatus): boolean {
  return status.state === "ready" || status.state === "sending" || status.state === "waiting";
}

// Scheduled exports (internal/transfer/schedule.go): the backend writes a
// full export into the export directory on a schedule, next to the nightly
// dumps. Admins set the schedule here and download the files.
export const SCHEDULED_URL = "/api/admin/transfer/scheduled";

export type ScheduledRun = {
  started_at: string;
  // Null while it runs.
  finished_at: string | null;
  file: string | null;
  size: number | null;
  error: string | null;
};

export type ScheduledFile = { name: string; size: number; created_at: string };

export type ScheduleView = {
  // False when the server has no export directory (STATUSLY_EXPORT_DIR).
  available: boolean;
  settings: SettingInfo[];
  last_run: ScheduledRun | null;
  // Null while the schedule is off.
  next_run: string | null;
  // Newest first.
  files: ScheduledFile[];
  files_error?: string;
};

export function getSchedule(): Promise<ScheduleView> {
  return request<ScheduleView>("GET", SCHEDULED_URL);
}

// A null value resets a setting to its default. A 422 answer has `fields`.
export function saveSchedule(settings: Record<string, SettingValue | null>): Promise<ScheduleView> {
  return change<ScheduleView>("PUT", SCHEDULED_URL, { settings });
}

// A plain link: the browser saves the file as it streams in.
export function scheduledFileURL(name: string): string {
  return `${SCHEDULED_URL}/${encodeURIComponent(name)}`;
}
