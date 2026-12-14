import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Display } from "@/lib/displays";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { Displays } from "./displays";

const router = { push: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));
const toastSuccess = vi.fn();
vi.mock("sonner", () => ({ toast: { success: (...a: unknown[]) => toastSuccess(...a), error: vi.fn() } }));

const TV: Display = {
  id: 1,
  slug: "office-tv",
  name: "Office TV",
  template: "overview",
  access: "token",
  theme: "dark",
  low_power: false,
  pixel_shift: true, alert: "off", alert_repeat_minutes: 0,
  dim_schedule: null,
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-01T10:00:00Z",
};

type Call = { method: string; url: string; body: unknown };

// The backend with `displays` stored. POST answers the new display, or 422
// for the slug "taken".
function mockBackend(displays: Display[]) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (method === "GET") return json(200, { displays });
      if (method === "DELETE") return new Response(null, { status: 204 });
      if (body.slug === "taken") return json(422, { error: "Check the highlighted fields.", fields: { slug: "Another display uses this address." } });
      return json(201, { display: { ...TV, id: 7, ...body } });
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

describe("Displays", () => {
  it("lists each display with its address, template and access", async () => {
    mockBackend([TV, { ...TV, id: 2, slug: "noc", name: "NOC wall", template: "server_wall", access: "public" }]);
    renderWithProviders(<Displays />);

    const tv = (await screen.findByText("Office TV")).closest("tr")!;
    expect(tv).toHaveTextContent("office-tv");
    expect(tv).toHaveTextContent("Overview");
    expect(tv).toHaveTextContent("Display token");
    expect(within(tv).getByRole("link", { name: "Office TV" })).toHaveAttribute("href", "/admin/displays/1");

    const noc = screen.getByText("NOC wall").closest("tr")!;
    expect(noc).toHaveTextContent("Server wall");
    expect(noc).toHaveTextContent("Public link");
  });

  it("adds a display with a slug made from its name and the template picked, and opens its editor", async () => {
    const calls = mockBackend([]);
    const { user } = renderWithProviders(<Displays />);

    await user.click(await screen.findByRole("button", { name: "Add display" }));
    const dialog = screen.getByRole("dialog");
    // Each template says what it shows.
    expect(within(dialog).getByText("One tile per server with its CPU, memory and disk use.")).toBeInTheDocument();
    await user.type(within(dialog).getByLabelText("Name"), "Hall TV");
    expect(within(dialog).getByLabelText("Address")).toHaveValue("hall-tv");
    await user.click(within(dialog).getByRole("radio", { name: /Incident focus/ }));
    await user.click(within(dialog).getByRole("button", { name: "Add display" }));

    await waitFor(() => expect(router.push).toHaveBeenCalledWith("/admin/displays/7"));
    expect(writes(calls)).toEqual([
      { method: "POST", url: "/api/displays", body: { name: "Hall TV", slug: "hall-tv", template: "incident_focus" } },
    ]);
  });

  it("shows the backend's field error on the address", async () => {
    mockBackend([]);
    const { user } = renderWithProviders(<Displays />);

    await user.click(await screen.findByRole("button", { name: "Add display" }));
    const dialog = screen.getByRole("dialog");
    await user.type(within(dialog).getByLabelText("Name"), "Taken");
    await user.click(within(dialog).getByRole("button", { name: "Add display" }));

    expect(await within(dialog).findByText("Another display uses this address.")).toBeInTheDocument();
    expect(router.push).not.toHaveBeenCalled();
  });

  it("deletes a display after asking", async () => {
    const calls = mockBackend([TV]);
    const { user } = renderWithProviders(<Displays />);

    await user.click(await screen.findByRole("button", { name: "Actions for Office TV" }));
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Delete" }));

    await waitFor(() => expect(screen.queryByText("Office TV")).not.toBeInTheDocument());
    expect(writes(calls)).toEqual([{ method: "DELETE", url: "/api/displays/1", body: undefined }]);
  });
});
