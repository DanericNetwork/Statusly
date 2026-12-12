// The admin transfer page (internal/transfer). An export is one file with
// the whole instance, encrypted with a passphrase.
//
// The download is a plain form post into a hidden frame, not a fetch: the
// browser then saves the file to disk as it streams in, so a big export
// never sits in the page's memory.

import { z } from "zod";

import { csrfToken } from "./session";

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
