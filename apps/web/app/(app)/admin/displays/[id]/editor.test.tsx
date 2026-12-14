import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Display, DisplayServer } from "@/lib/displays";
import type { MonitorSummary } from "@/lib/monitors";
import { resetCsrfToken } from "@/lib/session";
import type { PageGroup } from "@/lib/status-pages";
import { renderWithProviders } from "@/test/render";

import { DisplayEditor } from "./editor";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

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

function summary(id: number, name: string): MonitorSummary {
  return { id, name, status: "up", url: null, status_since: "2026-12-01T10:00:00Z", uptime_24h: 100, uptime_30d: 100, last_check: null, uptime_bar: [] };
}

const AGENTS = [
  { id: 10, name: "edge" },
  { id: 11, name: "core" },
  { id: 12, name: "backup" },
];

type Call = { method: string; url: string; body: unknown };

// The backend with one display, two monitors and the agents above. PATCH
// answers the display changed, or 422 for the time zone "Mars/Olympus";
// PUT …/contents answers the contents with their names.
function mockBackend(contents: { groups: PageGroup[]; servers: DisplayServer[] } = { groups: [], servers: [] }) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (url === "/api/monitors/summary") return json(200, { monitors: [summary(1, "Website"), summary(2, "API")] });
      if (url === "/api/admin/agents") return json(200, { agents: AGENTS, builtin: { available: false, removed: false } });
      if (url === "/api/displays/1" && method === "GET") return json(200, { display: TV, ...contents });
      if (url === "/api/displays/1/tokens" && method === "GET") return json(200, { tokens: [] });
      if (method === "PATCH") {
        if (body.dim_schedule?.time_zone === "Mars/Olympus") {
          return json(422, { error: "Check the highlighted fields.", fields: { "dim_schedule.time_zone": "Choose a time zone such as Europe/Amsterdam." } });
        }
        return json(200, { display: { ...TV, ...body } });
      }
      if (method === "PUT") {
        const name = (id: number) => AGENTS.find((a) => a.id === id)!.name;
        return json(200, {
          groups: body.groups.map((g: PageGroup) => ({ ...g, monitors: g.monitors.map((m) => ({ ...m, monitor_name: "x" })) })),
          servers: body.servers.map((s: { agent_id: number }) => ({ agent_id: s.agent_id, agent_name: name(s.agent_id) })),
        });
      }
      return json(404, { error: "This display doesn't exist." });
    }),
  );
  return calls;
}

const writes = (calls: Call[]) => calls.filter((c) => c.method !== "GET");

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  toastSuccess.mockClear();
  toastError.mockClear();
});

describe("DisplayEditor", () => {
  it("saves the settings with a dim schedule", async () => {
    const calls = mockBackend();
    const { user } = renderWithProviders(<DisplayEditor id="1" />);

    await user.click(await screen.findByRole("tab", { name: "Appearance" }));
    await user.click(screen.getByRole("radio", { name: /Light/ }));
    await user.click(screen.getByRole("switch", { name: "Low-power device" }));
    await user.click(screen.getByRole("switch", { name: "Dim on a schedule" }));
    expect(screen.getByLabelText("Dim from")).toHaveValue("22:00");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(toastSuccess).toHaveBeenCalledWith("Office TV is saved."));
    const [patch] = writes(calls);
    expect(patch.method).toBe("PATCH");
    expect(patch.body).toMatchObject({
      theme: "light",
      low_power: true,
      pixel_shift: true,
      alert: "off",
      alert_repeat_minutes: 0,
      dim_schedule: { start: "22:00", end: "07:00", time_zone: expect.any(String) },
    });
  });

  it("saves an outage alert, offering the repeat only once it is on", async () => {
    const calls = mockBackend();
    const { user } = renderWithProviders(<DisplayEditor id="1" />);

    await user.click(await screen.findByRole("tab", { name: "Appearance" }));
    expect(screen.queryByRole("combobox", { name: "Repeat while it lasts" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("combobox", { name: "Outage alert" }));
    await user.click(await screen.findByRole("option", { name: "Full-screen banner for a few seconds" }));
    await user.click(screen.getByRole("combobox", { name: "Repeat while it lasts" }));
    await user.click(await screen.findByRole("option", { name: "Every 5 minutes" }));
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(toastSuccess).toHaveBeenCalledWith("Office TV is saved."));
    expect(writes(calls)[0].body).toMatchObject({ alert: "banner", alert_repeat_minutes: 5 });
  });

  it("puts the backend's field error on the time zone and opens its tab", async () => {
    mockBackend();
    const { user } = renderWithProviders(<DisplayEditor id="1" />);
    const zone = vi.spyOn(Intl.DateTimeFormat.prototype, "resolvedOptions");
    zone.mockReturnValue({ ...new Intl.DateTimeFormat().resolvedOptions(), timeZone: "Mars/Olympus" });

    await user.click(await screen.findByRole("tab", { name: "Appearance" }));
    await user.click(screen.getByRole("switch", { name: "Dim on a schedule" }));
    await user.click(screen.getByRole("tab", { name: "General" }));
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("Choose a time zone such as Europe/Amsterdam.")).toBeVisible();
    expect(screen.getByRole("tab", { name: /Appearance/ })).toHaveAttribute("aria-selected", "true");
    zone.mockRestore();
  });

  it("adds, orders and saves servers, and shows only what the template uses", async () => {
    const calls = mockBackend({ groups: [], servers: [{ agent_id: 10, agent_name: "edge" }] });
    const { user } = renderWithProviders(<DisplayEditor id="1" />);

    await user.click(await screen.findByRole("tab", { name: "Contents" }));
    expect(screen.getByText("Monitors")).toBeInTheDocument();
    await user.click(screen.getByRole("combobox", { name: "Server to add" }));
    await user.click(await screen.findByRole("option", { name: "core" }));
    await user.click(screen.getByRole("button", { name: "Add server" }));
    await user.click(screen.getByRole("button", { name: "Move core up" }));
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(toastSuccess).toHaveBeenCalled());
    expect(writes(calls)).toEqual([
      { method: "PUT", url: "/api/displays/1/contents", body: { groups: [], servers: [{ agent_id: 11 }, { agent_id: 10 }] } },
    ]);

    // The server wall shows no monitors.
    await user.click(screen.getByRole("tab", { name: "Appearance" }));
    await user.click(screen.getByRole("radio", { name: /Server wall/ }));
    await user.click(screen.getByRole("tab", { name: "Contents" }));
    expect(screen.queryByText("Monitors")).not.toBeInTheDocument();
    expect(screen.getByText("core")).toBeInTheDocument();
  });

  it("does not offer a public display the server wall, and refuses one made public", async () => {
    const calls = mockBackend();
    const { user } = renderWithProviders(<DisplayEditor id="1" />);

    await user.click(await screen.findByRole("tab", { name: "Appearance" }));
    await user.click(screen.getByRole("radio", { name: /Server wall/ }));
    await user.click(screen.getByRole("tab", { name: "General" }));
    await user.click(screen.getByRole("radio", { name: /Public/ }));
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText(/needs a display with token access\./)).toBeVisible();
    expect(screen.getByRole("radio", { name: /Server wall/ })).toBeDisabled();
    expect(screen.getByText(/server metrics are internal/)).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);
  });

  it("says when the display doesn't exist", async () => {
    mockBackend();
    renderWithProviders(<DisplayEditor id="abc" />);
    expect(await screen.findByText("This display doesn't exist.")).toBeInTheDocument();
    expect(within(document.body).getByRole("link", { name: "Back to displays" })).toHaveAttribute("href", "/admin/displays");
  });
});
