// The status pages API (internal/statuspage): the typed client, its types,
// and the form schemas of the editor. Schema messages are keys under
// "FormErrors" in the message files.

import { z } from "zod";

import { request } from "./api";
import { change } from "./session";

// The backend's statuspage.Styles, the default first. The web app shows a
// style only once it has a component for it (components/public-status).
export const STYLES = ["bars", "list", "cards"] as const;
export type StatusPageStyle = (typeof STYLES)[number];

// light and dark are fixed; auto follows the visitor's system setting.
export const THEMES = ["auto", "light", "dark"] as const;
export type StatusPageTheme = (typeof THEMES)[number];

export const HISTORY_DAYS = [30, 60, 90] as const;

// Matches the backend's limits in internal/statuspage.
export const MAX_SLUG_LENGTH = 64;
export const MAX_TITLE_LENGTH = 100;
export const MAX_DESCRIPTION_LENGTH = 1000;
export const MAX_GROUPS = 50;
export const MAX_PAGE_MONITORS = 200;
export const MAX_GROUP_NAME_LENGTH = 100;
export const MAX_DISPLAY_NAME_LENGTH = 100;
export const MAX_IMAGE_SIZE = 512 * 1024;
export const MAX_CUSTOM_CSS_BYTES = 64 * 1024;
export const MAX_CUSTOM_HTML_BYTES = 16 * 1024;
export const MAX_PASSWORDS = 50;
export const MIN_PAGE_PASSWORD_LENGTH = 6;
export const MAX_PAGE_PASSWORD_LENGTH = 128;
export const MAX_PASSWORD_LABEL_LENGTH = 100;

// The image types the backend accepts, for the file picker.
export const IMAGE_TYPES = "image/png,image/svg+xml,image/webp";

export type ImageKind = "logo" | "favicon";

// A page's logo or favicon. url serves it to signed-in users; its ?v=
// changes with every upload.
export type StatusPageImage = { url: string; content_type: string; size: number; updated_at: string };

export type StatusPage = {
  id: number;
  slug: string;
  title: string;
  description: string;
  style: string;
  /** #rrggbb, or null for the theme's own colour. */
  accent_color: string | null;
  theme: StatusPageTheme;
  show_uptime: boolean;
  show_response_times: boolean;
  history_days: number;
  header_html: string;
  footer_html: string;
  published: boolean;
  noindex: boolean;
  /** Whether visitors need one of the page's passwords to open it. */
  password_protected: boolean;
  custom_css: string;
  /** Whether the custom CSS may load images and fonts from other sites. */
  allow_external_resources: boolean;
  logo: StatusPageImage | null;
  favicon: StatusPageImage | null;
  created_at: string;
  updated_at: string;
};

// A monitor on a page. display_name, when set, replaces the monitor's own
// name, monitor_name, on the page. show_url shows the address an http
// monitor checks; a display's monitors don't have it.
export type PageMonitor = { monitor_id: number; display_name: string | null; show_url?: boolean; monitor_name: string };

// A section of a page with its monitors in order. An empty name shows them
// without a heading.
export type PageGroup = { name: string; monitors: PageMonitor[] };

// A POST or PATCH body. A field left out keeps its value (PATCH) or gets
// its default (POST). An empty accent_color removes it.
export type StatusPageInput = Partial<{
  slug: string;
  title: string;
  description: string;
  style: string;
  accent_color: string;
  theme: StatusPageTheme;
  show_uptime: boolean;
  show_response_times: boolean;
  history_days: number;
  header_html: string;
  footer_html: string;
  published: boolean;
  noindex: boolean;
  password_protected: boolean;
  custom_css: string;
  allow_external_resources: boolean;
}>;

// The body of PUT …/layout: every group with its monitors, in order.
export type LayoutInput = { name: string; monitors: { monitor_id: number; display_name: string | null; show_url?: boolean }[] }[];

const SLUG_PATTERN = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?$/;

const slug = z
  .string()
  .trim()
  .toLowerCase()
  .min(1, "slugRequired")
  .max(MAX_SLUG_LENGTH, "slugTooLong")
  .regex(SLUG_PATTERN, "slugInvalid");

// What the backend's checkCSS refuses in custom CSS, as a FormErrors key, or
// null. A basic check: the page's Content-Security-Policy is what keeps the
// CSS from loading what it shouldn't.
const IMPORT_PATTERN = /@import\s*(?:url\(\s*)?(?:"([^"]*)"|'([^']*)'|([^\s"');]*))/gi;

export function customCssProblem(css: string): string | null {
  if (new TextEncoder().encode(css).length > MAX_CUSTOM_CSS_BYTES) return "customCssTooLong";
  if (css.toLowerCase().includes("</style")) return "customCssStyleTag";
  for (const m of css.matchAll(IMPORT_PATTERN)) {
    const url = m[1] ?? m[2] ?? m[3] ?? "";
    if (!url.toLowerCase().startsWith("https://")) return "customCssImport";
  }
  return null;
}

const customCss = z
  .string()
  .trim()
  .superRefine((css, ctx) => {
    const problem = customCssProblem(css);
    if (problem) ctx.addIssue({ code: "custom", message: problem });
  });

// Header and footer HTML are only limited in size here: the backend
// sanitizes them, and is the only place that does (htmlPreview shows its
// result).
const customHtml = z
  .string()
  .trim()
  .refine((html) => new TextEncoder().encode(html).length <= MAX_CUSTOM_HTML_BYTES, "customHtmlTooLong");

const title = z.string().trim().min(1, "titleRequired").max(MAX_TITLE_LENGTH, "titleTooLong");

// A new page: only what it needs to exist. The rest has defaults and is set
// in the editor.
export const newStatusPageSchema = z.object({ title, slug });

// Every setting the editor's form holds. The layout and the images are
// saved apart from it.
export const statusPageSchema = z.object({
  title,
  slug,
  description: z.string().trim().max(MAX_DESCRIPTION_LENGTH, "descriptionTooLong"),
  style: z.string(),
  theme: z.enum(THEMES),
  accent_color: z.union([z.literal(""), z.string().regex(/^#[0-9a-fA-F]{6}$/, "accentInvalid")]),
  show_uptime: z.boolean(),
  show_response_times: z.boolean(),
  history_days: z.number().refine((n) => (HISTORY_DAYS as readonly number[]).includes(n)),
  published: z.boolean(),
  noindex: z.boolean(),
  password_protected: z.boolean(),
  custom_css: customCss,
  allow_external_resources: z.boolean(),
  header_html: customHtml,
  footer_html: customHtml,
});

export type StatusPageValues = z.infer<typeof statusPageSchema>;

export function valuesFrom(page: StatusPage): StatusPageValues {
  return {
    title: page.title,
    slug: page.slug,
    description: page.description,
    style: page.style,
    theme: page.theme,
    accent_color: page.accent_color ?? "",
    show_uptime: page.show_uptime,
    show_response_times: page.show_response_times,
    history_days: page.history_days,
    published: page.published,
    noindex: page.noindex,
    password_protected: page.password_protected,
    custom_css: page.custom_css,
    allow_external_resources: page.allow_external_resources,
    header_html: page.header_html,
    footer_html: page.footer_html,
  };
}

// A slug made from a title: lower case, accents dropped, anything else
// between letters and digits a single hyphen.
export function slugify(text: string): string {
  return text
    .normalize("NFKD")
    .replace(/[\u0300-\u036f]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, MAX_SLUG_LENGTH)
    .replace(/-+$/, "");
}

// Where the page is public once published (served by the web app).
export function publicPath(slugValue: string): string {
  return `/status/${slugValue}`;
}

export async function listStatusPages(): Promise<StatusPage[]> {
  return (await request<{ status_pages: StatusPage[] }>("GET", "/api/status-pages")).status_pages;
}

export async function getStatusPage(id: number): Promise<{ status_page: StatusPage; groups: PageGroup[] }> {
  return request<{ status_page: StatusPage; groups: PageGroup[] }>("GET", `/api/status-pages/${id}`);
}

// A 422 has `fields`, such as fields.slug for an address another page uses.
export async function createStatusPage(input: StatusPageInput): Promise<StatusPage> {
  return (await change<{ status_page: StatusPage }>("POST", "/api/status-pages", input)).status_page;
}

export async function updateStatusPage(id: number, input: StatusPageInput): Promise<StatusPage> {
  return (await change<{ status_page: StatusPage }>("PATCH", `/api/status-pages/${id}`, input)).status_page;
}

export type CustomHtml = { header_html: string; footer_html: string };

// The header and footer HTML as the backend sanitizes them on save, for the
// editor's preview. A 422 has fields.header_html or fields.footer_html.
export async function htmlPreview(html: CustomHtml): Promise<CustomHtml> {
  return change<CustomHtml>("POST", "/api/status-pages/html-preview", html);
}

export async function deleteStatusPage(id: number): Promise<void> {
  await change<null>("DELETE", `/api/status-pages/${id}`);
}

// Replaces the whole layout. A 422 names problems by place, such as
// "groups.1.monitors.0.monitor_id".
export async function saveLayout(id: number, groups: LayoutInput): Promise<PageGroup[]> {
  return (await change<{ groups: PageGroup[] }>("PUT", `/api/status-pages/${id}/layout`, { groups })).groups;
}

// Uploads the file as the page's logo or favicon. A 422 has fields.<kind>.
export async function setStatusPageImage(id: number, kind: ImageKind, file: Blob): Promise<StatusPage> {
  return (await change<{ status_page: StatusPage }>("PUT", `/api/status-pages/${id}/${kind}`, file)).status_page;
}

export async function removeStatusPageImage(id: number, kind: ImageKind): Promise<StatusPage> {
  return (await change<{ status_page: StatusPage }>("DELETE", `/api/status-pages/${id}/${kind}`)).status_page;
}

// A password visitors open a protected page with. The backend keeps it
// encrypted rather than hashed, so members can see it and share it again.
export type StatusPagePassword = {
  id: number;
  label: string;
  password: string;
  created_at: string;
  last_used_at: string | null;
};

// The page's passwords, the oldest first.
export async function listStatusPagePasswords(id: number): Promise<StatusPagePassword[]> {
  return (await request<{ passwords: StatusPagePassword[] }>("GET", `/api/status-pages/${id}/passwords`)).passwords;
}

// A 422 has fields.label or fields.password; a 409 (code
// "too_many_passwords") means the page has MAX_PASSWORDS already.
export async function createStatusPagePassword(id: number, input: { label: string; password: string }): Promise<StatusPagePassword> {
  return (await change<{ password: StatusPagePassword }>("POST", `/api/status-pages/${id}/passwords`, input)).password;
}

// Deletes a password: everyone who opened the page with it is locked out.
export async function deleteStatusPagePassword(id: number, passwordId: number): Promise<void> {
  await change<null>("DELETE", `/api/status-pages/${id}/passwords/${passwordId}`);
}

// The link that opens a protected page with a password: the web app's
// proxy unlocks the page and drops the password from the address.
export function statusPagePasswordPath(slugValue: string, password: string): string {
  return `${publicPath(slugValue)}?password=${encodeURIComponent(password)}`;
}

export function statusPageShareLink(origin: string, slugValue: string, password: string): string {
  return `${origin}${statusPagePasswordPath(slugValue, password)}`;
}

// Letters and digits that can't be mistaken for each other when read
// aloud or typed over: no 0/o/O, 1/i/l/I.
const PASSWORD_ALPHABET = "abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789";
const GENERATED_PASSWORD_LENGTH = 16;

// A random password from PASSWORD_ALPHABET. Bytes past the last whole
// multiple of the alphabet's size are skipped, so every character is as
// likely.
export function generatePassword(): string {
  const limit = 256 - (256 % PASSWORD_ALPHABET.length);
  let out = "";
  while (out.length < GENERATED_PASSWORD_LENGTH) {
    for (const byte of crypto.getRandomValues(new Uint8Array(GENERATED_PASSWORD_LENGTH * 2))) {
      if (byte < limit && out.length < GENERATED_PASSWORD_LENGTH) out += PASSWORD_ALPHABET[byte % PASSWORD_ALPHABET.length];
    }
  }
  return out;
}
