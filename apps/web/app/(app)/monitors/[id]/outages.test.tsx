import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { toLocalInput } from "@/lib/incidents";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { Outages } from "./outages";

const router = { push: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const STARTED = "2026-12-01T08:00:12Z";

type Call = { method: string; url: string; body: unknown };

function mockBackend() {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (url === "/api/monitors/1/outages") {
        return json(200, {
          outages: [{ id: 5, started_at: STARTED, ended_at: "2026-12-01T08:05:30Z", message: "status 503" }],
          next: null,
        });
      }
      if (url === "/api/monitors") return json(200, { monitors: [{ id: 2, name: "Mail" }, { id: 1, name: "Website" }] });
      if (url === "/api/status-pages") return json(200, { status_pages: [] });
      if (url === "/api/incidents" && method === "POST") return json(201, { incident: { id: 9, title: body.title } });
      return json(404, { error: "Not found." });
    }),
  );
  return calls;
}

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  router.push.mockClear();
});

describe("Outages", () => {
  it("creates an incident from an outage with the monitor and its start filled in", async () => {
    const calls = mockBackend();
    const { user } = renderWithProviders(<Outages monitorId={1} reload={0} />);

    const row = within(await screen.findByRole("table", { name: "Outages" })).getAllByRole("row")[1];
    await user.click(within(row).getByRole("button", { name: "Create incident" }));

    const dialog = screen.getByRole("dialog");
    expect(await within(dialog).findByRole("checkbox", { name: "Website" })).toBeChecked();
    expect(within(dialog).getByRole("checkbox", { name: "Mail" })).not.toBeChecked();
    expect(within(dialog).getByLabelText("Started at")).toHaveValue(toLocalInput(STARTED));

    await user.type(within(dialog).getByLabelText("Title"), "Website is down");
    await user.type(within(dialog).getByLabelText("First message"), "We are looking into it.");
    await user.click(within(dialog).getByRole("button", { name: "Create incident" }));

    await waitFor(() => expect(router.push).toHaveBeenCalledWith("/incidents/9"));
    expect(calls.find((c) => c.method === "POST")?.body).toEqual({
      title: "Website is down",
      impact: "minor",
      message: "We are looking into it.",
      started_at: STARTED,
      monitor_ids: [1],
      status_page_ids: [],
    });
  });
});
