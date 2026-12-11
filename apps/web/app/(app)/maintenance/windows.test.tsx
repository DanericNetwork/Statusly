import { act, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { MaintenanceWindow } from "@/lib/maintenance";
import { resetCsrfToken } from "@/lib/session";
import { FakeEventSource } from "@/test/fake-event-source";
import { renderWithProviders } from "@/test/render";

import { Windows } from "./windows";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

function win(id: number, title: string, extra: Partial<MaintenanceWindow> = {}): MaintenanceWindow {
  return {
    id,
    title,
    description: "",
    recurrence: "weekly",
    starts_at: "2026-12-13T02:00",
    ends_at: "2026-12-13T03:00",
    duration_minutes: 60,
    weekdays: [0],
    day_of_month: null,
    time_zone: "Europe/Amsterdam",
    enabled: true,
    notify: false,
    monitor_ids: [1, 2],
    locations: [],
    state: "upcoming",
    current: null,
    next: { starts_at: "2026-12-13T01:00:00Z", ends_at: "2026-12-13T02:00:00Z" },
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-01T00:00:00Z",
    ...extra,
  };
}

const BACKUP = win(1, "Backup", { state: "active", current: { starts_at: "2026-12-11T01:00:00Z", ends_at: "2026-12-11T23:00:00Z" } });
const DEPLOY = win(2, "Deploy");
const LEGACY = win(3, "Legacy", { state: "disabled", enabled: false });
const MOVE = win(4, "Move", { state: "past", recurrence: "once", next: null });

type Call = { method: string; url: string };

function mockBackend(windows: MaintenanceWindow[], endNow: "ok" | "not_active" = "ok") {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      calls.push({ method, url });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (method === "GET") return json(200, { windows, locations: [{ location: "master", monitors: 2 }] });
      if (url.endsWith("/end-now")) {
        return endNow === "ok"
          ? json(200, { window: { ...BACKUP, state: "upcoming", current: null } })
          : json(409, { error: "Not in effect.", code: "not_active" });
      }
      return new Response(null, { status: 204 });
    }),
  );
  return calls;
}

const section = (name: string) => screen.getByRole("table", { name });
const gets = (calls: Call[]) => calls.filter((c) => c.method === "GET" && c.url === "/api/maintenance").length;

beforeEach(() => {
  resetCsrfToken();
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
});
afterEach(() => {
  vi.unstubAllGlobals();
  toastSuccess.mockClear();
  toastError.mockClear();
});

describe("Windows", () => {
  it("groups windows by state, with disabled ones among the upcoming", async () => {
    mockBackend([BACKUP, DEPLOY, LEGACY, MOVE]);
    renderWithProviders(<Windows />);

    expect(await screen.findByRole("table", { name: "In progress" })).toHaveTextContent("Backup");
    const upcoming = section("Upcoming");
    expect(within(upcoming).getAllByRole("row").slice(1).map((r) => within(r).getAllByRole("cell")[0].textContent)).toEqual([
      expect.stringContaining("Deploy"),
      expect.stringContaining("Legacy"),
    ]);
    expect(within(upcoming).getByText("Disabled")).toBeInTheDocument();
    expect(section("Past")).toHaveTextContent("Move");
  });

  it("offers end now only for an active window, and ends it", async () => {
    mockBackend([BACKUP, DEPLOY]);
    const { user } = renderWithProviders(<Windows />);

    await user.click(await screen.findByRole("button", { name: "Actions for Deploy" }));
    expect(screen.queryByRole("menuitem", { name: "End now" })).not.toBeInTheDocument();
    await user.keyboard("{Escape}");

    await user.click(screen.getByRole("button", { name: "Actions for Backup" }));
    await user.click(await screen.findByRole("menuitem", { name: "End now" }));
    await waitFor(() => expect(toastSuccess).toHaveBeenCalledWith("Backup has ended."));
    expect(screen.queryByRole("table", { name: "In progress" })).not.toBeInTheDocument();
  });

  it("says so when the window wasn't in effect any more", async () => {
    const calls = mockBackend([BACKUP], "not_active");
    const { user } = renderWithProviders(<Windows />);

    await user.click(await screen.findByRole("button", { name: "Actions for Backup" }));
    const before = gets(calls);
    await user.click(await screen.findByRole("menuitem", { name: "End now" }));
    await waitFor(() => expect(toastError).toHaveBeenCalledWith("Backup isn't in progress."));
    expect(gets(calls)).toBeGreaterThan(before);
  });

  it("reads the list again when a monitor enters or leaves maintenance", async () => {
    const calls = mockBackend([DEPLOY]);
    renderWithProviders(<Windows />);
    await screen.findByRole("table", { name: "Upcoming" });
    const before = gets(calls);

    act(() =>
      FakeEventSource.latest().send("monitor_state", JSON.stringify({ monitor_id: 1, from: "up", to: "down", at: "", message: "" })),
    );
    expect(gets(calls)).toBe(before);
    act(() =>
      FakeEventSource.latest().send("monitor_state", JSON.stringify({ monitor_id: 1, from: "up", to: "maintenance", at: "", message: "" })),
    );
    await waitFor(() => expect(gets(calls)).toBe(before + 1));
  });

  it("shows an empty state with a way to add a window", async () => {
    mockBackend([]);
    renderWithProviders(<Windows />);
    expect(await screen.findByRole("button", { name: "Add maintenance window" })).toBeInTheDocument();
  });
});
