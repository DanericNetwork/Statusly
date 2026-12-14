import { act, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { emptyBar, type Monitor, type MonitorSummary } from "@/lib/monitors";
import { resetCsrfToken } from "@/lib/session";
import { FakeEventSource } from "@/test/fake-event-source";
import { renderWithProviders } from "@/test/render";

import { Monitors } from "./monitors";
import { pickOption } from "@/test/select";

const toastSuccess = vi.fn();
vi.mock("sonner", () => ({ toast: { success: (...a: unknown[]) => toastSuccess(...a), error: vi.fn() } }));

function monitor(id: number, name: string, extra: Partial<Monitor> = {}): Monitor {
  return {
    id,
    name,
    type: "http",
    config: { url: `https://${name.toLowerCase()}.example.com`, method: "GET" },
    interval_seconds: 60,
    timeout_seconds: 10,
    retries: 0,
    paused: false,
    tags: [],
    channel_ids: [],
    locations: ["master"],
    confirmation: "quorum",
    public_url: null,
    status: "up",
    status_since: "2026-12-10T10:00:00Z",
    created_at: "2026-12-01T10:00:00Z",
    updated_at: "2026-12-01T10:00:00Z",
    ...extra,
  };
}

const API = monitor(2, "API", { tags: ["prod", "eu"], status: "down" });
const BLOG = monitor(3, "Blog", { status: "paused", paused: true });
const WEBSITE = monitor(1, "Website", { tags: ["prod"] });

// Every hour of the bar had 10 checks, all up.
function summary(m: Monitor, latency: number | null): MonitorSummary {
  return {
    id: m.id,
    name: m.name,
    status: m.status,
    url: null, status_since: m.status_since,
    uptime_24h: 100,
    uptime_30d: 100,
    last_check: latency === null ? null : { checked_at: new Date().toISOString(), status: "up", latency_ms: latency, message: "status 200" },
    uptime_bar: emptyBar().map((h) => ({ ...h, checks: 10, up: 10 })),
  };
}

type Call = { method: string; url: string; body: unknown };

function mockBackend(monitors: Monitor[], latencies: Record<number, number | null> = {}) {
  const calls: Call[] = [];
  const fetchMock = vi.fn(async (url: string, init: RequestInit = {}) => {
    const method = init.method ?? "GET";
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ method, url, body });
    const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
    if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
    if (url === "/api/agents") return json(200, { agents: [{ id: 4, name: "Amsterdam", status: "online", last_seen_at: null }] });
    if (method === "GET" && url === "/api/monitors") return json(200, { monitors });
    if (method === "GET" && url === "/api/monitors/summary") {
      return json(200, { monitors: monitors.map((m) => summary(m, latencies[m.id] ?? null)) });
    }
    if (method === "POST" && url === "/api/monitors") {
      const push = body.type === "push" ? { push_token: "TOKEN", push_url: "https://status.example.com/api/push/TOKEN" } : {};
      return json(201, { monitor: monitor(9, body.name, { ...body, ...push, status: "pending" }) });
    }
    const action = /^\/api\/monitors\/(\d+)\/(pause|resume)$/.exec(url);
    if (method === "POST" && action) {
      const m = monitors.find((x) => x.id === Number(action[1]))!;
      const paused = action[2] === "pause";
      return json(200, { monitor: { ...m, paused, status: paused ? "paused" : "pending" } });
    }
    if (method === "DELETE") return new Response(null, { status: 204 });
    return json(404, { error: "Not found." });
  });
  vi.stubGlobal("fetch", fetchMock);
  return { calls, fetchMock };
}

function row(name: string) {
  return screen.getByRole("row", { name: new RegExp(name) });
}

const loads = (calls: Call[]) => calls.filter((c) => c.method === "GET" && c.url === "/api/monitors").length;

beforeEach(() => {
  resetCsrfToken();
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
});
afterEach(() => {
  vi.unstubAllGlobals();
  toastSuccess.mockClear();
});

describe("Monitors", () => {
  it("groups monitors by tag, with status, latency and the last 24 hours", async () => {
    mockBackend([API, BLOG, WEBSITE], { 1: 123 });
    renderWithProviders(<Monitors />);

    const prod = await screen.findByRole("region", { name: "prod" });
    expect(within(prod).getAllByRole("row").map((r) => r.textContent)).toEqual([
      expect.stringContaining("Name"),
      expect.stringContaining("API"),
      expect.stringContaining("Website"),
    ]);
    expect(within(screen.getByRole("region", { name: "eu" })).getByText("API")).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "No tag" })).getByText("Blog")).toBeInTheDocument();

    const website = within(prod).getByRole("row", { name: /Website/ });
    expect(within(website).getByRole("img", { name: "Up" })).toBeInTheDocument();
    expect(within(website).getByText("123 ms")).toBeInTheDocument();
    expect(within(website).getByText("https://website.example.com")).toBeInTheDocument();
    expect(within(website).getByRole("img", { name: "Uptime in the last 24 hours: 100%" })).toBeInTheDocument();
    expect(within(row("Blog")).getByRole("img", { name: "Paused" })).toBeInTheDocument();
  });

  it("shows a degraded monitor and the locations it runs from", async () => {
    mockBackend([monitor(1, "Website", { locations: ["master", "4"], status: "degraded" })]);
    renderWithProviders(<Monitors />);

    const website = await screen.findByRole("row", { name: /Website/ });
    expect(within(website).getByRole("img", { name: "Degraded" })).toBeInTheDocument();
    expect(within(website).getByText("Degraded")).toBeInTheDocument();
    expect(await within(website).findByText("from This server and Amsterdam")).toBeInTheDocument();
  });

  it("counts a location's failed check as up while the monitor isn't down by its rule", async () => {
    mockBackend([monitor(1, "Website", { locations: ["master", "4"] })], { 1: 123 });
    renderWithProviders(<Monitors />);
    await screen.findByText("123 ms");

    act(() =>
      FakeEventSource.latest().send(
        "check_result",
        JSON.stringify({
          monitor_id: 1,
          location: "4",
          checked_at: new Date().toISOString(),
          status: "down",
          latency_ms: 4012,
          message: "status 503",
          monitor_down: false,
        }),
      ),
    );

    // The location's own check shows as the last one, but uptime stays whole.
    expect(within(row("Website")).getByText("4,012 ms")).toBeInTheDocument();
    expect(within(row("Website")).getByText("100%")).toBeInTheDocument();
  });

  it("applies check results and status changes as they arrive", async () => {
    const { calls } = mockBackend([WEBSITE], { 1: 123 });
    renderWithProviders(<Monitors />);
    await screen.findByText("123 ms");
    const before = loads(calls);

    act(() => {
      const source = FakeEventSource.latest();
      source.send(
        "check_result",
        JSON.stringify({ monitor_id: 1, location: "master", checked_at: new Date().toISOString(), status: "down", latency_ms: 4012, message: "status 503", monitor_down: true }),
      );
      source.send("monitor_state", JSON.stringify({ monitor_id: 1, from: "up", to: "down", at: new Date().toISOString(), message: "status 503" }));
    });

    expect(within(row("Website")).getByText("4,012 ms")).toBeInTheDocument();
    expect(within(row("Website")).getByRole("img", { name: "Down" })).toBeInTheDocument();
    // 240 checks up, then one down.
    expect(within(row("Website")).getByText("99.6%")).toBeInTheDocument();
    expect(loads(calls)).toBe(before);
  });

  it("leaves checks during maintenance out of the uptime, but shows their latency", async () => {
    mockBackend([WEBSITE], { 1: 123 });
    renderWithProviders(<Monitors />);
    await screen.findByText("123 ms");

    act(() => {
      const source = FakeEventSource.latest();
      source.send("monitor_state", JSON.stringify({ monitor_id: 1, from: "up", to: "maintenance", at: new Date().toISOString(), message: "" }));
      source.send(
        "check_result",
        JSON.stringify({
          monitor_id: 1,
          location: "master",
          checked_at: new Date().toISOString(),
          status: "down",
          latency_ms: 4012,
          message: "status 503",
          maintenance: true,
          monitor_down: true,
        }),
      );
    });

    expect(within(row("Website")).getByText("4,012 ms")).toBeInTheDocument();
    expect(within(row("Website")).getByRole("img", { name: "Maintenance" })).toBeInTheDocument();
    expect(within(row("Website")).getByText("100%")).toBeInTheDocument();
  });

  it("shows a new monitor's first result without a reload", async () => {
    const { calls } = mockBackend([]);
    const { user } = renderWithProviders(<Monitors />);

    expect(await screen.findByText("No monitors yet.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Add monitor" }));
    const sheet = await screen.findByRole("dialog", { name: "Add monitor" });
    await user.type(within(sheet).getByLabelText("Name"), "Shop");
    await user.type(within(sheet).getByLabelText("URL to check"), "https://shop.example.com");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(within(row("Shop")).getByRole("img", { name: "Pending" })).toBeInTheDocument();
    const before = loads(calls);

    act(() => {
      const source = FakeEventSource.latest();
      source.send(
        "check_result",
        JSON.stringify({ monitor_id: 9, location: "master", checked_at: new Date().toISOString(), status: "up", latency_ms: 87, message: "status 200", monitor_down: false }),
      );
      source.send("monitor_state", JSON.stringify({ monitor_id: 9, from: "pending", to: "up", at: new Date().toISOString(), message: "status 200" }));
    });

    expect(within(row("Shop")).getByText("87 ms")).toBeInTheDocument();
    expect(within(row("Shop")).getByRole("img", { name: "Up" })).toBeInTheDocument();
    expect(within(row("Shop")).getByText("100%")).toBeInTheDocument();
    expect(loads(calls)).toBe(before);
  });

  it("keeps the editor open on a new push monitor to show its URL", async () => {
    mockBackend([]);
    const { user } = renderWithProviders(<Monitors />);

    expect(await screen.findByText("No monitors yet.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Add monitor" }));
    const sheet = await screen.findByRole("dialog", { name: "Add monitor" });
    await user.click(within(sheet).getByRole("radio", { name: /Push \(heartbeat\)/ }));
    await user.type(within(sheet).getByLabelText("Name"), "Backup");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    const edit = await screen.findByRole("dialog", { name: "Edit Backup" });
    expect(within(edit).getByLabelText("URL to call")).toHaveValue("https://status.example.com/api/push/TOKEN");
  });

  it("reads everything again when the stream reconnects or names an unknown monitor", async () => {
    const { calls } = mockBackend([WEBSITE]);
    renderWithProviders(<Monitors />);
    await screen.findByText("Website");

    act(() => FakeEventSource.latest().open());
    await waitFor(() => expect(loads(calls)).toBe(2));

    act(() =>
      FakeEventSource.latest().send(
        "monitor_state",
        JSON.stringify({ monitor_id: 42, from: "pending", to: "up", at: new Date().toISOString(), message: "" }),
      ),
    );
    await waitFor(() => expect(loads(calls)).toBe(3));
  });

  it("filters by search, status, tag and type", async () => {
    mockBackend([API, BLOG, WEBSITE]);
    const { user } = renderWithProviders(<Monitors />);
    await screen.findByText("Blog");
    // Each monitor once, in the order shown, though it is in a row per tag.
    const names = () => [
      ...new Set(screen.queryAllByRole("row").map((r) => r.querySelector("td .font-medium")?.textContent).filter(Boolean)),
    ];

    await user.type(screen.getByRole("searchbox", { name: "Search monitors" }), "blog.example");
    expect(names()).toEqual(["Blog"]);
    await user.clear(screen.getByRole("searchbox", { name: "Search monitors" }));

    await pickOption(user, screen.getByRole("combobox", { name: "Filter by tag" }), "eu");
    expect(names()).toEqual(["API"]);
    expect(screen.queryByRole("region", { name: "prod" })).not.toBeInTheDocument();
    await pickOption(user, screen.getByRole("combobox", { name: "Filter by tag" }), "All tags");

    await user.click(within(screen.getByRole("group", { name: "Filter by status" })).getByRole("button", { name: /Down/ }));
    expect(names()).toEqual(["API"]);

    await pickOption(user, screen.getByRole("combobox", { name: "Filter by type" }), "HTTP(S) request");
    await user.type(screen.getByRole("searchbox", { name: "Search monitors" }), "nothing like it");
    expect(screen.getByText("No monitors match these filters.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(names()).toEqual(["API", "Website", "Blog"]);
  });

  it("pauses at once and asks before deleting", async () => {
    const { calls } = mockBackend([WEBSITE]);
    const { user } = renderWithProviders(<Monitors />);

    await user.click(await screen.findByRole("button", { name: "Actions for Website" }));
    await user.click(await screen.findByRole("menuitem", { name: "Pause" }));
    await waitFor(() => expect(within(row("Website")).getByRole("img", { name: "Paused" })).toBeInTheDocument());
    expect(calls.some((c) => c.method === "POST" && c.url === "/api/monitors/1/pause")).toBe(true);
    expect(toastSuccess).toHaveBeenCalledWith("Website is paused.");

    await user.click(screen.getByRole("button", { name: "Actions for Website" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    const confirm = await screen.findByRole("alertdialog", { name: "Delete Website?" });
    expect(calls.some((c) => c.method === "DELETE")).toBe(false);
    await user.click(within(confirm).getByRole("button", { name: "Delete" }));

    expect(await screen.findByText("No monitors yet.")).toBeInTheDocument();
    expect(calls.find((c) => c.method === "DELETE")?.url).toBe("/api/monitors/1");
  });
});
