import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Display, DisplayToken } from "@/lib/displays";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { ScreenLinks } from "./screen-links";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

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

const KITCHEN: DisplayToken = { id: 7, label: "Kitchen", created_at: "2026-12-01T10:00:00Z", last_used_at: null };

type Call = { method: string; url: string; body: unknown };

function mockBackend(tokens: DisplayToken[]) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (url === "/api/displays/1/tokens" && method === "GET") return json(200, { tokens });
      if (url === "/api/displays/1/tokens" && method === "POST") {
        return json(201, { token: { id: 8, label: body.label, created_at: "2026-12-13T10:00:00Z", last_used_at: null }, secret: "SECRETTOKEN" });
      }
      if (url === "/api/displays/1/tokens/7" && method === "DELETE") return new Response(null, { status: 204 });
      return json(404, { error: "nope" });
    }),
  );
  return calls;
}

beforeEach(() => resetCsrfToken());
afterEach(() => vi.unstubAllGlobals());

describe("ScreenLinks", () => {
  it("makes a link and shows it once", async () => {
    const calls = mockBackend([]);
    const { user } = renderWithProviders(<ScreenLinks display={TV} />);
    expect(await screen.findByText("No screen links yet.")).toBeInTheDocument();
    expect(screen.queryByText("Public link")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Create link" }));
    expect(screen.getByText("Enter a label, such as where the screen is.")).toBeInTheDocument();

    await user.type(screen.getByLabelText("Label"), "Lobby TV{Enter}");
    expect(await screen.findByText("Link for Lobby TV")).toBeInTheDocument();
    expect(screen.getByDisplayValue("http://localhost:3000/display/t/SECRETTOKEN")).toBeInTheDocument();
    expect(calls.find((c) => c.method === "POST")?.body).toEqual({ label: "Lobby TV" });
    expect(screen.getByRole("cell", { name: "Lobby TV" })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.queryByDisplayValue(/SECRETTOKEN/)).not.toBeInTheDocument();
  });

  it("lists links with their last use and revokes one", async () => {
    const calls = mockBackend([KITCHEN, { ...KITCHEN, id: 9, label: "Hall", last_used_at: "2026-12-13T09:00:00Z" }]);
    const { user } = renderWithProviders(<ScreenLinks display={TV} />);
    const kitchen = (await screen.findByRole("cell", { name: "Kitchen" })).closest("tr")!;
    expect(within(kitchen).getByText("Never")).toBeInTheDocument();

    await user.click(within(kitchen).getByRole("button", { name: "Revoke" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Revoke" }));
    await waitFor(() => expect(screen.queryByRole("cell", { name: "Kitchen" })).not.toBeInTheDocument());
    expect(screen.getByRole("cell", { name: "Hall" })).toBeInTheDocument();
    expect(calls.some((c) => c.method === "DELETE" && c.url === "/api/displays/1/tokens/7")).toBe(true);
  });

  it("shows the public link of a public display", async () => {
    mockBackend([]);
    renderWithProviders(<ScreenLinks display={{ ...TV, access: "public" }} />);
    expect(await screen.findByDisplayValue("http://localhost:3000/display/office-tv")).toBeInTheDocument();
  });
});
