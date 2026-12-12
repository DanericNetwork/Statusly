// The setup wizard's restore from an export (internal/transfer). The admin
// uploads the file, gives its passphrase, checks the summary and confirms.
// The check and the restore run in the backend; the page polls the status.
// Every call sends the setup token, like the rest of the wizard.

import { ApiError, request } from "./api";

export const IMPORT_URL = "/api/setup/import";

export type RestoreState =
  | "none"
  | "uploaded"
  | "checking"
  | "checked"
  | "restoring"
  | "done"
  | "failed"
  // A direct transfer: the old server answered and waits for the admin to
  // confirm, then its export streams in.
  | "connected"
  | "receiving";

export type RestoreStep = "prepare" | "copy" | "secrets" | "migrate" | "check" | "finish";

export type RestoreSummary = {
  source_url: string;
  created_at: string;
  app_version: string;
  schema_version: number;
  history: boolean;
  // Taken in move mode: the old server took no changes after it.
  final: boolean;
  size: number;
  tables: number;
  rows: number;
};

export type RestoreProgress = { step: RestoreStep; table?: string; tables_done: number; tables: number };

export type RestoreStatus = {
  state: RestoreState;
  size?: number;
  summary?: RestoreSummary;
  progress?: RestoreProgress;
  error?: string;
  code?: string;
  // The version that wrote the export, when it is too new for this server.
  version?: string;
  // A direct transfer: the old server, and the bytes of its stream so far.
  source?: TransferSource;
  received?: number;
  // The restore worked, but the old server didn't hear of it.
  report_failed?: boolean;
};

// What the old server says about itself in a direct transfer.
export type TransferSource = {
  name: string;
  url: string;
  version: string;
  schema_version: number;
  instance_id: string;
  database_bytes: number;
};

// The order of the steps, for the progress bar.
export const RESTORE_STEPS: RestoreStep[] = ["prepare", "copy", "secrets", "migrate", "check", "finish"];

function call(method: string, url: string, token: string, body?: unknown) {
  return request<RestoreStatus>(method, url, { "X-Setup-Token": token }, body);
}

export function restoreStatus(token: string) {
  return call("GET", `${IMPORT_URL}/status`, token);
}

export function checkExport(token: string, passphrase: string) {
  return call("POST", `${IMPORT_URL}/check`, token, { passphrase });
}

export function startRestore(token: string) {
  return call("POST", `${IMPORT_URL}/start`, token);
}

export function discardUpload(token: string) {
  return call("DELETE", IMPORT_URL, token);
}

// Uploads the file as the request body. XMLHttpRequest, not fetch: only it
// reports upload progress. onProgress gets the share sent, from 0 to 1.
export function uploadExport(token: string, file: Blob, onProgress: (share: number) => void): Promise<RestoreStatus> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", `${IMPORT_URL}/upload`);
    xhr.setRequestHeader("X-Setup-Token", token);
    xhr.setRequestHeader("Content-Type", "application/octet-stream");
    xhr.setRequestHeader("Accept", "application/json");
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable && e.total > 0) onProgress(e.loaded / e.total);
    };
    xhr.onload = () => {
      let data: Record<string, unknown> = {};
      try {
        data = JSON.parse(xhr.responseText);
      } catch {
        // not JSON, such as a proxy's error page
      }
      if (xhr.status >= 200 && xhr.status < 300) {
        resolve(data as RestoreStatus);
        return;
      }
      const message = typeof data.error === "string" ? data.error : `HTTP ${xhr.status}`;
      reject(new ApiError(message, xhr.status, data));
    };
    xhr.onerror = () => reject(new ApiError("network error", 0, {}));
    xhr.send(file);
  });
}

// Whether the backend is busy and the page should keep polling.
export function isRunning(status: RestoreStatus): boolean {
  return status.state === "receiving" || status.state === "checking" || status.state === "restoring";
}

// A direct transfer from another Statusly (internal/transfer/pull.go): the
// admin pastes a transfer code of the old server, checks what it is, and
// confirms. Status and discard are the restore's routes.
export const TRANSFER_URL = "/api/setup/transfer";

export function connectTransfer(token: string, code: string, newURL: string) {
  return call("POST", `${TRANSFER_URL}/connect`, token, { code, new_url: newURL });
}

export function startTransfer(token: string) {
  return call("POST", `${TRANSFER_URL}/start`, token);
}

// The share of the restore done, from 0 to 1: each step counts the same,
// and loading the tables moves within its step.
export function restoreShare(progress?: RestoreProgress): number {
  if (!progress) return 0;
  const i = Math.max(RESTORE_STEPS.indexOf(progress.step), 0);
  const within = progress.step === "copy" && progress.tables > 0 ? progress.tables_done / progress.tables : 0;
  return (i + within) / RESTORE_STEPS.length;
}

// Formats a byte count, such as "1.4 GB".
export function formatBytes(bytes: number, locale?: string): string {
  const units = ["byte", "kilobyte", "megabyte", "gigabyte", "terabyte"] as const;
  let value = bytes;
  let unit = 0;
  while (value >= 1000 && unit < units.length - 1) {
    value /= 1000;
    unit++;
  }
  return new Intl.NumberFormat(locale, {
    style: "unit",
    unit: units[unit],
    unitDisplay: "short",
    maximumFractionDigits: unit === 0 ? 0 : 1,
  }).format(value);
}
