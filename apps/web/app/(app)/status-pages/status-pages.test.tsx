import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetCsrfToken } from "@/lib/session";
import type { StatusPage } from "@/lib/status-pages";
import { renderWithProviders } from "@/test/render";

import { StatusPages } from "./status-pages";

const router = { push: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));
const toastSuccess = vi.fn();
vi.mock("sonner", () => ({ toast: { success: (...a: unknown[]) => toastSuccess(...a), error: vi.fn() } }));

const ACME: StatusPage = {
  id: 1,
  slug: "acme",
  title: "Acme Cloud",
  description: "",
  style: "bars",
  accent_color: null,
  theme: "auto",
  show_uptime: true,
  show_response_times: false,
  history_days: 90,
  header_html: "",
  footer_html: "",
  published: true,
  noindex: false,
  password_protected: false,
  custom_css: "",
  allow_external_resources: false,
  logo: null,
  favicon: null,
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-01T10:00:00Z",
};

type Call = { method: string; url: string; body: unknown };

// The backend with `pages` stored. POST answers `created`, or 422 for the
// slug "taken".
function mockBackend(pages: StatusPage[]) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (method === "GET") return json(200, { status_pages: pages });
      if (method === "DELETE") return new Response(null, { status: 204 });
      if (body.slug === "taken") return json(422, { error: "Check the highlighted fields.", fields: { slug: "Another status page uses this address." } });
      return json(201, { status_page: { ...ACME, id: 7, published: false, ...body } });
    }),
  );
  return calls;
}

const writes = (calls: Call[]) => calls.filter((c) => c.method !== "GET");

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  router.push.mockClear();
  toastSuccess.mockClear();
});

describe("StatusPages", () => {
  it("links a published page to its public address, and marks a draft without a link", async () => {
    mockBackend([ACME, { ...ACME, id: 2, slug: "internal", title: "Internal tools", published: false, password_protected: true }]);
    renderWithProviders(<StatusPages />);

    const acme = (await screen.findByText("Acme Cloud")).closest("tr")!;
    expect(acme).toHaveTextContent("Published");
    expect(acme).not.toHaveTextContent("Password");
    expect(within(acme).getByRole("link", { name: "/status/acme" })).toHaveAttribute("href", "/status/acme");
    expect(within(acme).getByRole("link", { name: "Acme Cloud" })).toHaveAttribute("href", "/status-pages/1");

    const internal = screen.getByText("Internal tools").closest("tr")!;
    expect(internal).toHaveTextContent("Draft");
    expect(internal).toHaveTextContent("Password");
    expect(internal).toHaveTextContent("Not public");
    expect(within(internal).queryByRole("link", { name: /\/status\// })).not.toBeInTheDocument();
  });

  it("adds a page with a slug made from its title, and opens its editor", async () => {
    const calls = mockBackend([]);
    const { user } = renderWithProviders(<StatusPages />);

    await user.click(await screen.findByRole("button", { name: "Add status page" }));
    const dialog = screen.getByRole("dialog");
    await user.type(within(dialog).getByLabelText("Title"), "Café Ünited Status!");
    expect(within(dialog).getByLabelText("Address")).toHaveValue("cafe-united-status");
    await user.click(within(dialog).getByRole("button", { name: "Add status page" }));

    await waitFor(() => expect(router.push).toHaveBeenCalledWith("/status-pages/7"));
    expect(writes(calls)).toEqual([
      { method: "POST", url: "/api/status-pages", body: { title: "Café Ünited Status!", slug: "cafe-united-status" } },
    ]);
  });

  it("keeps a typed slug, and shows the backend's slug problem on the field", async () => {
    const calls = mockBackend([]);
    const { user } = renderWithProviders(<StatusPages />);

    await user.click(await screen.findByRole("button", { name: "Add status page" }));
    const dialog = screen.getByRole("dialog");
    await user.type(within(dialog).getByLabelText("Address"), "Taken");
    await user.type(within(dialog).getByLabelText("Title"), "Acme");
    expect(within(dialog).getByLabelText("Address")).toHaveValue("Taken");
    await user.click(within(dialog).getByRole("button", { name: "Add status page" }));

    expect(await within(dialog).findByText("Another status page uses this address.")).toBeInTheDocument();
    expect(writes(calls)[0].body).toEqual({ title: "Acme", slug: "taken" });
    expect(router.push).not.toHaveBeenCalled();
  });

  it("refuses an address that isn't a slug before sending it", async () => {
    const calls = mockBackend([]);
    const { user } = renderWithProviders(<StatusPages />);

    await user.click(await screen.findByRole("button", { name: "Add status page" }));
    const dialog = screen.getByRole("dialog");
    await user.type(within(dialog).getByLabelText("Title"), "Acme");
    await user.clear(within(dialog).getByLabelText("Address"));
    await user.type(within(dialog).getByLabelText("Address"), "-acme");
    await user.click(within(dialog).getByRole("button", { name: "Add status page" }));

    expect(await within(dialog).findByText(/Use lower-case letters, digits and hyphens/)).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);
  });

  it("deletes a page after asking", async () => {
    const calls = mockBackend([ACME]);
    const { user } = renderWithProviders(<StatusPages />);

    await user.click(await screen.findByRole("button", { name: "Actions for Acme Cloud" }));
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Delete" }));

    await waitFor(() => expect(writes(calls)).toEqual([{ method: "DELETE", url: "/api/status-pages/1", body: undefined }]));
    await waitFor(() => expect(screen.getByText("No status pages yet.")).toBeInTheDocument());
  });
});
