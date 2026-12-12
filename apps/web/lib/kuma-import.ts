// The Uptime Kuma import (internal/kuma): a kuma.db or a 1.x JSON backup,
// converted to the config file and imported through it. Previewed first;
// the preview is the same import, rolled back.

import type { ConfigKind, ConfigReport } from "./config-file";
import { change } from "./session";

export const KUMA_PREVIEW_URL = "/api/admin/kuma/import/preview";
export const KUMA_IMPORT_URL = "/api/admin/kuma/import";

// The largest file the backend takes (kuma.MaxSize). A kuma.db holds the
// history too, so it can be large.
export const MAX_KUMA_SIZE = 2 * 1024 * 1024 * 1024;

export type KumaSource = { format: "backup" | "sqlite"; version: string };

// An object of the Kuma file that isn't imported, and why.
export type KumaSkipped = { kind: ConfigKind; name: string; reason: string };

// A change made to an object on the way in.
export type KumaNote = { kind: ConfigKind; name: string; message: string };

// A push monitor: it gets a new URL, known once it is imported.
export type KumaPush = { ref: string; name: string; url: string };

export type KumaReport = ConfigReport & {
  source: KumaSource;
  skipped: KumaSkipped[];
  notes: KumaNote[];
  push: KumaPush[];
};

function withAgent(url: string, dockerAgent: string): string {
  return dockerAgent ? `${url}?${new URLSearchParams({ docker_agent: dockerAgent })}` : url;
}

// Both send the picked file as it is. dockerAgent names the agent that runs
// the Docker monitors; without one they are skipped. Objects Statusly
// refuses are skipped too, so a 422 is rare: a file that isn't Kuma's.
export function previewKuma(file: Blob, dockerAgent: string): Promise<KumaReport> {
  return change<KumaReport>("POST", withAgent(KUMA_PREVIEW_URL, dockerAgent), file);
}

export function importKuma(file: Blob, dockerAgent: string): Promise<KumaReport> {
  return change<KumaReport>("POST", withAgent(KUMA_IMPORT_URL, dockerAgent), file);
}
