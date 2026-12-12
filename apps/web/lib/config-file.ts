// The config file (internal/configdoc): readable JSON with the monitors,
// status pages, notification channels and maintenance windows, without
// secrets or history. An import is previewed first; the preview is the
// same import, rolled back.

import { ApiError } from "./api";
import { change } from "./session";

export const CONFIG_EXPORT_URL = "/api/admin/config/export";
export const CONFIG_PREVIEW_URL = "/api/admin/config/import/preview";
export const CONFIG_IMPORT_URL = "/api/admin/config/import";

// The largest file the backend takes (configdoc.MaxSize).
export const MAX_CONFIG_SIZE = 8 << 20;

export type ConfigAction = "create" | "update" | "unchanged" | "skip";
export type ConfigKind = "monitor" | "status_page" | "channel" | "maintenance_window";

export type ConfigItem = {
  kind: ConfigKind;
  ref: string;
  name: string;
  action: ConfigAction;
  // Where the object is in the file, as a JSON path.
  at: string;
};

// A secret the file leaves open that this server doesn't hold either.
export type OpenSecret = {
  kind: ConfigKind;
  ref: string;
  name: string;
  path: string;
  at: string;
};

// A reference the import leaves out, such as an agent that doesn't exist.
export type ConfigWarning = { at: string; message: string };

export type ConfigReport = {
  applied: boolean;
  items: ConfigItem[];
  counts: Partial<Record<ConfigAction, number>>;
  secrets: OpenSecret[];
  warnings: ConfigWarning[];
};

// Both send the picked file as it is. A file with problems is a 422 with
// the JSON path of each problem in fields (see fieldErrors).
export function previewConfig(file: Blob): Promise<ConfigReport> {
  return change<ConfigReport>("POST", CONFIG_PREVIEW_URL, file);
}

export function importConfig(file: Blob): Promise<ConfigReport> {
  return change<ConfigReport>("POST", CONFIG_IMPORT_URL, file);
}

// The warnings of a refused file: what the import left out before it found
// the problems, which may explain them.
export function refusalWarnings(err: unknown): ConfigWarning[] {
  if (!(err instanceof ApiError) || !Array.isArray(err.body.warnings)) return [];
  return err.body.warnings.filter(
    (w): w is ConfigWarning => typeof w?.at === "string" && typeof w?.message === "string",
  );
}
