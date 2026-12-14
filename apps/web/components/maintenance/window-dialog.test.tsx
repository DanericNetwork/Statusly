import { screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { MaintenanceWindow } from "@/lib/maintenance";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { WindowDialog } from "./window-dialog";
import { pickOption } from "@/test/select";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const SAVED: MaintenanceWindow = {
  id: 7,
  title: "Patch night",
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
  monitor_ids: [1],
  locations: [],
  state: "upcoming",
  current: null,
  next: null,
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-01T00:00:00Z",
};

type Call = { method: string; url: string; body: Record<string, unknown> };

function mockBackend(answer: "ok" | "invalid" = "ok") {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      calls.push({ method, url, body: typeof init.body === "string" ? JSON.parse(init.body) : {} });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (url === "/api/agents") return json(200, { agents: [{ id: 3, name: "Frankfurt", status: "online", last_seen_at: null }] });
      if (url === "/api/monitors") {
        return json(200, {
          monitors: [
            { id: 1, name: "Website", type: "http", config: { url: "https://acme.example" }, tags: ["web"] },
            { id: 2, name: "API", type: "http", config: { url: "https://api.acme.example" }, tags: ["backend"] },
            { id: 3, name: "Database", type: "tcp", config: { host: "db.internal", port: 5432 }, tags: ["backend"] },
          ],
        });
      }
      if (answer === "invalid") {
        return json(422, { error: "Check the fields.", fields: { starts_at: "Pick a start in the future.", locations: "Unknown agent." } });
      }
      return json(201, { window: SAVED });
    }),
  );
  return calls;
}

function open(window: MaintenanceWindow | null, onSaved = vi.fn()) {
  const result = renderWithProviders(
    <WindowDialog
      open
      onOpenChange={() => {}}
      window={window}
      locations={[
        { location: "master", monitors: 2 },
        { location: "3", monitors: 1 },
        // An agent GET /api/agents doesn't have.
        { location: "5", monitors: 1 },
      ]}
      onSaved={onSaved}
    />,
  );
  return { ...result, onSaved };
}

const writes = (calls: Call[]) => calls.filter((c) => c.method !== "GET" && c.url !== "/api/auth/csrf");

beforeEach(() => resetCsrfToken());
afterEach(() => vi.unstubAllGlobals());

describe("WindowDialog", () => {
  it("sends a weekly window with its days, time and duration", async () => {
    const calls = mockBackend();
    const { user, onSaved } = open(null);

    await user.type(screen.getByLabelText("Title"), "Patch night");
    await pickOption(user, screen.getByLabelText("Repeat"), "Every week");
    await user.click(screen.getByRole("button", { name: "Saturday" }));
    await user.click(screen.getByRole("button", { name: "Sunday" }));
    await user.clear(screen.getByLabelText("First day"));
    await user.type(screen.getByLabelText("First day"), "2026-12-13");
    await user.clear(screen.getByLabelText("Start time"));
    await user.type(screen.getByLabelText("Start time"), "02:00");
    await user.clear(screen.getByLabelText("Duration (minutes)"));
    await user.type(screen.getByLabelText("Duration (minutes)"), "90");
    await user.click(await screen.findByLabelText("Website"));
    await user.click(screen.getByLabelText(/This server/));
    await user.click(screen.getByRole("button", { name: "Add window" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    const [post] = writes(calls);
    expect(post.method).toBe("POST");
    expect(post.url).toBe("/api/maintenance");
    expect(post.body).toMatchObject({
      title: "Patch night",
      recurrence: "weekly",
      starts_at: "2026-12-13T02:00",
      duration_minutes: 90,
      weekdays: [0, 6],
      day_of_month: null,
      monitor_ids: [1],
      locations: ["master"],
      enabled: true,
      notify: false,
    });
    expect(post.body).not.toHaveProperty("ends_at");
  });

  it("refuses a window that covers nothing, before asking the backend", async () => {
    const calls = mockBackend();
    const { user } = open(null);

    await user.type(screen.getByLabelText("Title"), "Upgrade");
    await user.click(screen.getByRole("button", { name: "Add window" }));

    expect(await screen.findByText("Pick at least one monitor or agent.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);
  });

  it("names the agents by their names", async () => {
    const calls = mockBackend();
    const { user, onSaved } = open(null);

    await user.type(screen.getByLabelText("Title"), "Network work");
    await user.click(await screen.findByLabelText(/Frankfurt/));
    expect(screen.getByLabelText(/Agent #5/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Add window" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(writes(calls)[0].body).toMatchObject({ locations: ["3"] });
  });

  it("finds monitors and agents by search, and keeps a ticked one the search hides", async () => {
    const calls = mockBackend();
    const { user, onSaved } = open(null);

    await user.type(screen.getByLabelText("Title"), "Backend upgrade");
    const search = await screen.findByRole("textbox", { name: "Search monitors" });
    // By tag.
    await user.type(search, "backend");
    expect(screen.queryByLabelText("Website")).not.toBeInTheDocument();
    await user.click(screen.getByLabelText("API"));
    // By target.
    await user.clear(search);
    await user.type(search, "db.internal{Enter}");
    expect(screen.queryByLabelText("API")).not.toBeInTheDocument();
    await user.click(screen.getByLabelText("Database"));
    await user.clear(search);
    await user.type(search, "nothing like it");
    expect(screen.getByText("No monitors match.")).toBeInTheDocument();

    await user.type(screen.getByRole("textbox", { name: "Search agents" }), "frank");
    expect(screen.queryByLabelText(/This server/)).not.toBeInTheDocument();
    await user.click(screen.getByLabelText(/Frankfurt/));

    // Enter in a search didn't submit the window.
    expect(writes(calls)).toEqual([]);
    await user.click(screen.getByRole("button", { name: "Add window" }));
    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(writes(calls)[0].body).toMatchObject({ monitor_ids: [2, 3], locations: ["3"] });
  });

  it("puts the backend's field errors on the fields shown", async () => {
    const calls = mockBackend("invalid");
    const { user } = open(SAVED);

    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("Pick a start in the future.")).toBeInTheDocument();
    expect(screen.getByLabelText("First day")).toHaveAttribute("aria-invalid", "true");
    expect(screen.getByText("Unknown agent.")).toBeInTheDocument();
    expect(writes(calls)[0]).toMatchObject({ method: "PATCH", url: "/api/maintenance/7" });
  });
});
