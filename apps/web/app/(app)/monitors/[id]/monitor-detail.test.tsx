import { act, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { AgentSummary } from "@/lib/agents";
import type { CheckResult, LocationState, Monitor, Outage, ServerPoint, ServerSnapshot, Stats, StatsRange } from "@/lib/monitors";
import type { Delivery } from "@/lib/notifications";
import { resetCsrfToken } from "@/lib/session";
import { FakeEventSource } from "@/test/fake-event-source";
import { renderWithProviders } from "@/test/render";

import { MonitorDetail } from "./monitor-detail";

const router = { push: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));
const toastSuccess = vi.fn();
vi.mock("sonner", () => ({ toast: { success: (...a: unknown[]) => toastSuccess(...a), error: vi.fn() } }));

const WEBSITE: Monitor = {
  id: 1,
  name: "Website",
  type: "http",
  config: { url: "https://website.example.com", method: "GET" },
  interval_seconds: 60,
  timeout_seconds: 10,
  retries: 0,
  paused: false,
  tags: ["prod"],
  channel_ids: [],
  locations: ["master"],
  confirmation: "quorum",
  status: "up",
  status_since: "2026-12-10T10:00:00Z",
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-01T10:00:00Z",
};

const UPTIME: Record<StatsRange, number | null> = { "24h": 100, "7d": 99.5, "30d": 99.25, "90d": null };

// Stats with no checks in 24h, and checks in the other ranges.
function stats(range: StatsRange): Stats {
  const raw = range === "24h";
  const latency = { latency_avg_ms: 123, latency_min_ms: 100, latency_max_ms: 150, latency_p95_ms: 140 };
  return {
    range,
    from: "2026-12-01T00:00:00Z",
    to: "2026-12-02T00:00:00Z",
    resolution: raw ? "raw" : range === "7d" ? "hour" : "day",
    checks: raw ? 0 : 10,
    up: raw ? 0 : 10,
    uptime: UPTIME[range],
    latency_avg_ms: raw ? null : 123,
    series: raw
      ? []
      : [
          {
            at: "2026-12-01T00:00:00Z",
            checks: 10,
            up: 10,
            latency_avg_ms: 123,
            latency_min_ms: 100,
            latency_max_ms: 150,
            latency_p95_ms: 140,
          },
        ],
    locations: raw ? [] : [{ location: "master", series: [{ at: "2026-12-01T00:00:00Z", ...latency }] }],
  };
}

function result(id: number, extra: Partial<CheckResult> = {}): CheckResult {
  return {
    id,
    checked_at: "2026-12-01T10:00:00Z",
    status: "up",
    latency_ms: 100 + id,
    maintenance: false,
    message: "status 200",
    source: "master",
    ...extra,
  };
}

function delivery(id: number, extra: Partial<Delivery> = {}): Delivery {
  return {
    id,
    event: "monitor_down",
    channel: { id: 3, name: "Ops hook", type: "webhook" },
    status: "sent",
    attempts: 1,
    created_at: "2026-12-01T08:00:00Z",
    sent_at: "2026-12-01T08:00:01Z",
    next_attempt_at: null,
    last_error: null,
    ...extra,
  };
}

const SERVER: Monitor = { ...WEBSITE, name: "Web server", type: "server", config: { cpu_percent: 90 }, locations: ["4"] };

const SNAPSHOT: ServerSnapshot = {
  checked_at: "2026-12-01T10:00:00Z",
  cpu_percent: 12.5,
  load1: 0.4,
  load5: 0.3,
  load15: 0.2,
  memory_used_bytes: 1_500_000_000,
  memory_total_bytes: 4_000_000_000,
  swap_used_bytes: 0,
  swap_total_bytes: 0,
  uptime_seconds: 3 * 86_400 + 4 * 3_600,
  os: "Debian GNU/Linux 12 (bookworm)",
  kernel: "6.1.0-18-amd64",
  disks: [{ mount: "/data", fs_type: "ext4", used_bytes: 333_000_000_000, available_bytes: 667_000_000_000, total_bytes: 1_000_000_000_000, used_percent: 33.3 }],
  interfaces: [{ name: "eth0", rx_bytes_per_second: 3_400_000, tx_bytes_per_second: 10.5 }],
};

const SERVER_POINT: ServerPoint = {
  at: "2026-12-01T10:00:00Z",
  samples: 1,
  cpu_percent: 12.5,
  cpu_percent_max: 12.5,
  load1: 0.4,
  memory_used_bytes: 1_500_000_000,
  memory_total_bytes: 4_000_000_000,
  swap_used_bytes: 0,
  swap_total_bytes: 0,
  disk_used_percent: 33.3,
  net_rx_bytes_per_second: 3_400_000,
  net_tx_bytes_per_second: 10.5,
};

type Call = { method: string; url: string };

// The backend for one monitor. `outages`, `notifications`, `results` and
// `agents` are what the next request reads, so a test can change them
// between requests; results are served two to a page.
function mockBackend(monitor: Monitor | null = WEBSITE) {
  const calls: Call[] = [];
  const data = {
    outages: [{ id: 5, started_at: "2026-12-01T08:00:00Z", ended_at: "2026-12-01T08:05:30Z", message: "status 503" }] as Outage[],
    results: [result(3, { maintenance: true }), result(2, { status: "down", latency_ms: null, message: "connection refused" }), result(1)],
    notifications: [delivery(1)],
    agents: [{ id: 4, name: "Amsterdam", status: "online", last_seen_at: "2026-12-10T10:00:00Z" }] as AgentSummary[],
    serverLatest: SNAPSHOT as ServerSnapshot | null,
    locations: [
      {
        location: "master",
        status: "up",
        failures: 0,
        counts: true,
        last_check: { checked_at: "2026-12-01T10:00:00Z", status: "up", latency_ms: 101, message: "status 200" },
      },
    ] as LocationState[],
  };
  const fetchMock = vi.fn(async (url: string, init: RequestInit = {}) => {
    const method = init.method ?? "GET";
    calls.push({ method, url });
    const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
    if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
    if (url === "/api/agents") return json(200, { agents: data.agents });
    if (!monitor) return json(404, { error: "This monitor doesn't exist." });
    if (method === "GET" && url === "/api/monitors/1") return json(200, { monitor });
    const range = /^\/api\/monitors\/1\/stats\?range=(\w+)$/.exec(url);
    if (range) return json(200, stats(range[1] as StatsRange));
    const server = /^\/api\/monitors\/1\/server-metrics\?range=(\w+)$/.exec(url);
    if (server) {
      const raw = server[1] === "24h";
      return json(200, {
        range: server[1],
        from: "2026-12-01T00:00:00Z",
        to: "2026-12-02T00:00:00Z",
        resolution: raw ? "raw" : server[1] === "7d" ? "hour" : "day",
        latest: data.serverLatest,
        series: data.serverLatest ? [{ ...SERVER_POINT, at: raw ? SERVER_POINT.at : "2026-12-01T00:00:00Z" }] : [],
      });
    }
    if (url === "/api/monitors/1/outages") return json(200, { outages: data.outages, next: null });
    if (url === "/api/monitors/1/locations") return json(200, { locations: data.locations });
    if (url === "/api/monitors/1/notifications") return json(200, { notifications: data.notifications, next: null });
    if (url.startsWith("/api/monitors/1/results")) {
      const start = url.endsWith("before=c2") ? 2 : 0;
      return json(200, { results: data.results.slice(start, start + 2), next: start === 0 ? "c2" : null });
    }
    const action = /^\/api\/monitors\/1\/(pause|resume)$/.exec(url);
    if (method === "POST" && action) {
      const paused = action[1] === "pause";
      return json(200, { monitor: { ...monitor, paused, status: paused ? "paused" : "pending" } });
    }
    if (method === "DELETE") return new Response(null, { status: 204 });
    return json(404, { error: "Not found." });
  });
  vi.stubGlobal("fetch", fetchMock);
  return { calls, data };
}

const count = (calls: Call[], url: string) => calls.filter((c) => c.method === "GET" && c.url === url).length;

// The title block: the name, then the status and since when.
const header = () => screen.getByRole("heading", { level: 1 }).parentElement!;

beforeEach(() => {
  resetCsrfToken();
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
});
afterEach(() => {
  vi.unstubAllGlobals();
  toastSuccess.mockClear();
  router.push.mockClear();
});

describe("MonitorDetail", () => {
  it("shows the monitor with its uptime, outages and latest checks", async () => {
    mockBackend();
    renderWithProviders(<MonitorDetail id="1" />);

    expect(await screen.findByRole("heading", { name: "Website" })).toBeInTheDocument();
    expect(within(header()).getByText("Up")).toBeInTheDocument();
    expect(screen.getByText("https://website.example.com")).toBeInTheDocument();

    const uptime = screen.getByRole("region", { name: "Uptime" });
    await waitFor(() => expect(within(uptime).getByText("99.25%")).toBeInTheDocument());
    expect(within(uptime).getByText("100%")).toBeInTheDocument();
    expect(within(uptime).getByText("99.5%")).toBeInTheDocument();
    expect(within(uptime).getByText("No checks")).toBeInTheDocument();

    const outages = await screen.findByRole("table", { name: "Outages" });
    const outage = within(outages).getAllByRole("row")[1];
    expect(outage).toHaveTextContent("5m 30s");
    expect(outage).toHaveTextContent("status 503");

    const results = await screen.findByRole("table", { name: "Latest checks" });
    expect(within(results).getAllByRole("row")).toHaveLength(3);
    expect(within(results).getByText("103 ms")).toBeInTheDocument();
    expect(within(results).getByText("connection refused")).toBeInTheDocument();
    expect(within(within(results).getAllByRole("row")[1]).getByText("Maintenance")).toBeInTheDocument();
  });

  it("names the agent it runs from and the place each check came from", async () => {
    const { data } = mockBackend({ ...WEBSITE, locations: ["4"] });
    data.results = [result(3, { source: "4" }), result(2, { source: "9" })];
    renderWithProviders(<MonitorDetail id="1" />);

    await waitFor(() => expect(within(header()).getByText("from Amsterdam")).toBeInTheDocument());
    const results = await screen.findByRole("table", { name: "Latest checks" });
    await waitFor(() => expect(within(results).getAllByRole("row")[1]).toHaveTextContent("Amsterdam"));
    // An agent the list doesn't have, such as one revoked since.
    expect(within(results).getAllByRole("row")[2]).toHaveTextContent("Agent #9");
  });

  it("shows each location's status, and explains a degraded monitor", async () => {
    const { calls, data } = mockBackend({ ...WEBSITE, locations: ["master", "4", "5"], status: "degraded" });
    data.locations = [
      {
        location: "master",
        status: "up",
        failures: 0,
        counts: true,
        last_check: { checked_at: "2026-12-01T10:00:00Z", status: "up", latency_ms: 87, message: "status 200" },
      },
      {
        location: "4",
        status: "down",
        failures: 3,
        counts: true,
        last_check: { checked_at: "2026-12-01T10:00:00Z", status: "down", latency_ms: null, message: "connection refused" },
      },
      { location: "5", status: "pending", failures: 0, counts: false, last_check: null },
    ];
    renderWithProviders(<MonitorDetail id="1" />);

    await screen.findByRole("heading", { name: /Website/ });
    expect(within(header()).getByText("Some locations fail, but not enough to count as down.")).toBeInTheDocument();
    expect(within(header()).getAllByText("Degraded")).not.toHaveLength(0);
    await waitFor(() => expect(within(header()).getByText("from This server, Amsterdam, and Agent #5")).toBeInTheDocument());

    const table = await screen.findByRole("table", { name: "Locations" });
    const [, master, amsterdam, offline] = within(table).getAllByRole("row");
    expect(master).toHaveTextContent("This server");
    expect(master).toHaveTextContent("Up");
    expect(master).toHaveTextContent("87 ms");
    await waitFor(() => expect(amsterdam).toHaveTextContent("Amsterdam"));
    expect(amsterdam).toHaveTextContent("Down");
    expect(amsterdam).toHaveTextContent("connection refused");
    expect(offline).toHaveTextContent("Offline, doesn't count");
    expect(offline).toHaveTextContent("No checks yet");

    // A check from one of them reads the states again.
    const before = count(calls, "/api/monitors/1/locations");
    act(() =>
      FakeEventSource.latest().send(
        "check_result",
        JSON.stringify({ monitor_id: 1, location: "4", checked_at: new Date().toISOString(), status: "up", latency_ms: 90, message: "" }),
      ),
    );
    await waitFor(() => expect(count(calls, "/api/monitors/1/locations")).toBe(before + 1));
  });

  it("narrows the checks to one location, from the first page", async () => {
    const { calls, data } = mockBackend({ ...WEBSITE, locations: ["master", "4"] });
    const { user } = renderWithProviders(<MonitorDetail id="1" />);
    const table = await screen.findByRole("table", { name: "Latest checks" });

    await user.click(screen.getByRole("button", { name: "Older" }));
    await waitFor(() => expect(screen.getByText("Page 2")).toBeInTheDocument());

    const filter = screen.getByRole("combobox", { name: "Filter by location" });
    await within(filter).findByRole("option", { name: "Amsterdam" });
    expect(within(filter).getAllByRole("option").map((o) => o.textContent)).toEqual(["All locations", "This server", "Amsterdam"]);
    data.results = [result(7, { source: "4", latency_ms: 77 })];
    await user.selectOptions(filter, "Amsterdam");

    await waitFor(() => expect(within(table).getByText("77 ms")).toBeInTheDocument());
    expect(screen.getByText("Page 1")).toBeInTheDocument();
    expect(calls.map((c) => c.url)).toContain("/api/monitors/1/results?location=4");
  });

  it("shows checks from this server as such", async () => {
    mockBackend();
    renderWithProviders(<MonitorDetail id="1" />);
    const results = await screen.findByRole("table", { name: "Latest checks" });
    expect(within(results).getByRole("columnheader", { name: "Checked from" })).toBeInTheDocument();
    expect(within(results).getAllByText("This server")).toHaveLength(2);
    expect(within(header()).queryByText(/^from /)).not.toBeInTheDocument();
  });

  it("switches the chart between ranges", async () => {
    mockBackend();
    const { user } = renderWithProviders(<MonitorDetail id="1" />);

    expect(await screen.findByText("No checks in this range.")).toBeInTheDocument();
    await user.click(screen.getByRole("tab", { name: "7 days" }));
    expect(screen.queryByText("No checks in this range.")).not.toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "7 days" })).toHaveAttribute("aria-selected", "true");
    await user.click(screen.getByRole("tab", { name: "24 hours" }));
    expect(screen.getByText("No checks in this range.")).toBeInTheDocument();
  });

  it("puts a new outage at the top as it starts, with the status", async () => {
    const { data } = mockBackend();
    renderWithProviders(<MonitorDetail id="1" />);
    await screen.findByRole("table", { name: "Outages" });

    const at = new Date().toISOString();
    data.outages = [{ id: 9, started_at: at, ended_at: null, message: "DNS: no such host" }, ...data.outages];
    act(() =>
      FakeEventSource.latest().send(
        "monitor_state",
        JSON.stringify({ monitor_id: 1, from: "up", to: "down", at, message: "DNS: no such host" }),
      ),
    );

    expect(within(header()).getByText("Down")).toBeInTheDocument();
    const outages = screen.getByRole("table", { name: "Outages" });
    await waitFor(() => expect(within(outages).getAllByRole("row")).toHaveLength(3));
    const newest = within(outages).getAllByRole("row")[1];
    expect(newest).toHaveTextContent("Ongoing");
    expect(newest).toHaveTextContent("DNS: no such host");
  });

  it("ignores events of other monitors", async () => {
    const { calls } = mockBackend();
    renderWithProviders(<MonitorDetail id="1" />);
    await screen.findByRole("table", { name: "Outages" });
    const outages = count(calls, "/api/monitors/1/outages");
    const results = count(calls, "/api/monitors/1/results");
    const notifications = count(calls, "/api/monitors/1/notifications");
    act(() => {
      const source = FakeEventSource.latest();
      source.send("monitor_state", JSON.stringify({ monitor_id: 2, from: "up", to: "down", at: new Date().toISOString(), message: "" }));
      source.send(
        "check_result",
        JSON.stringify({ monitor_id: 2, location: "master", checked_at: new Date().toISOString(), status: "up", latency_ms: 5, message: "" }),
      );
      source.send("notification_result", JSON.stringify({ id: 8, monitor_id: 2, channel_id: 3, status: "sent" }));
    });

    expect(within(header()).getByText("Up")).toBeInTheDocument();
    expect(count(calls, "/api/monitors/1/outages")).toBe(outages);
    expect(count(calls, "/api/monitors/1/results")).toBe(results);
    expect(count(calls, "/api/monitors/1/notifications")).toBe(notifications);
  });

  it("shows how its notifications went, and a send as it ends", async () => {
    const { data } = mockBackend();
    const retryAt = new Date(Date.now() + 10 * 60_000).toISOString();
    data.notifications = [
      delivery(2, {
        event: "monitor_up",
        channel: { id: 4, name: "Pager", type: "webhook" },
        status: "retrying",
        sent_at: null,
        next_attempt_at: retryAt,
        last_error: "status 502: bad gateway",
      }),
      delivery(1),
    ];
    renderWithProviders(<MonitorDetail id="1" />);

    const table = await screen.findByRole("table", { name: "Notifications" });
    const [, retrying, sent] = within(table).getAllByRole("row");
    expect(retrying).toHaveTextContent("Back up");
    expect(retrying).toHaveTextContent("Pager");
    expect(retrying).toHaveTextContent("Retrying");
    expect(retrying).toHaveTextContent("1 try, next in 10 minutes");
    expect(retrying).toHaveTextContent("status 502: bad gateway");
    expect(sent).toHaveTextContent("Down");
    expect(sent).toHaveTextContent("Ops hook");
    expect(sent).toHaveTextContent("first try");

    data.notifications = [
      { ...data.notifications[0], status: "sent", attempts: 2, sent_at: new Date().toISOString(), next_attempt_at: null },
      delivery(1),
    ];
    act(() => FakeEventSource.latest().send("notification_result", JSON.stringify({ id: 2, monitor_id: 1, channel_id: 4, status: "sent" })));
    await waitFor(() => expect(within(table).getAllByRole("row")[1]).toHaveTextContent("after 2 tries"));
    // The error of the failed try stays visible.
    expect(within(table).getAllByRole("row")[1]).toHaveTextContent("status 502: bad gateway");
  });

  it("pages through the checks, and shows new ones on the first page", async () => {
    const { calls, data } = mockBackend();
    const { user } = renderWithProviders(<MonitorDetail id="1" />);
    const table = await screen.findByRole("table", { name: "Latest checks" });
    expect(screen.getByRole("button", { name: "Newer" })).toBeDisabled();

    await user.click(screen.getByRole("button", { name: "Older" }));
    await waitFor(() => expect(within(table).getByText("101 ms")).toBeInTheDocument());
    expect(within(table).getAllByRole("row")).toHaveLength(2);
    expect(screen.getByText("Page 2")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Older" })).toBeDisabled();

    // A check on a later page leaves it as it is.
    const results = () => calls.filter((c) => c.url.startsWith("/api/monitors/1/results")).length;
    const before = results();
    const check = { monitor_id: 1, location: "master", checked_at: new Date().toISOString(), status: "up", latency_ms: 104, message: "status 200" };
    act(() => FakeEventSource.latest().send("check_result", JSON.stringify(check)));
    expect(results()).toBe(before);

    await user.click(screen.getByRole("button", { name: "Newer" }));
    data.results = [result(4), ...data.results];
    act(() => FakeEventSource.latest().send("check_result", JSON.stringify({ ...check, checked_at: new Date().toISOString() })));
    await waitFor(() => expect(within(table).getByText("104 ms")).toBeInTheDocument());
  });

  it("pauses at once, and goes back to the dashboard after deleting", async () => {
    const { calls } = mockBackend();
    const { user } = renderWithProviders(<MonitorDetail id="1" />);

    await user.click(await screen.findByRole("button", { name: "Pause" }));
    expect(await within(header()).findByText("Paused")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Resume" })).toBeInTheDocument();
    expect(calls.some((c) => c.method === "POST" && c.url === "/api/monitors/1/pause")).toBe(true);
    expect(toastSuccess).toHaveBeenCalledWith("Website is paused.");

    await user.click(screen.getByRole("button", { name: "Delete" }));
    const confirm = await screen.findByRole("alertdialog", { name: "Delete Website?" });
    expect(calls.some((c) => c.method === "DELETE")).toBe(false);
    await user.click(within(confirm).getByRole("button", { name: "Delete" }));

    await waitFor(() => expect(router.push).toHaveBeenCalledWith("/monitors"));
    expect(calls.find((c) => c.method === "DELETE")?.url).toBe("/api/monitors/1");
  });

  it("says so for a monitor that doesn't exist", async () => {
    mockBackend(null);
    renderWithProviders(<MonitorDetail id="1" />);
    expect(await screen.findByText("This monitor doesn't exist.")).toBeInTheDocument();
  });

  it("doesn't ask the backend about an id that can't be one", async () => {
    const { calls } = mockBackend();
    renderWithProviders(<MonitorDetail id="abc" />);
    expect(screen.getByText("This monitor doesn't exist.")).toBeInTheDocument();
    expect(calls.filter((c) => c.url.startsWith("/api/monitors"))).toEqual([]);
  });

  it("shows a server monitor's latest metrics instead of response times", async () => {
    const { calls } = mockBackend(SERVER);
    renderWithProviders(<MonitorDetail id="1" />);

    const latest = await screen.findByRole("region", { name: "Latest metrics" });
    expect(await within(latest).findByText("12.5%")).toBeInTheDocument();
    expect(within(latest).getByText("37.5%")).toBeInTheDocument();
    expect(within(latest).getByText("1.5 GB of 4 GB")).toBeInTheDocument();
    expect(within(latest).getByText("No swap")).toBeInTheDocument();
    expect(within(latest).getByText("0.40 · 0.30 · 0.20")).toBeInTheDocument();
    expect(within(latest).getByText("3d 4h")).toBeInTheDocument();
    expect(within(latest).getByText("Debian GNU/Linux 12 (bookworm)")).toBeInTheDocument();
    expect(within(latest).getByText("Kernel 6.1.0-18-amd64")).toBeInTheDocument();

    const disk = within(screen.getByRole("table", { name: "Disks" })).getAllByRole("row")[1];
    expect(disk).toHaveTextContent("/data");
    expect(disk).toHaveTextContent("ext4");
    expect(disk).toHaveTextContent("333 GB of 1 TB");
    expect(disk).toHaveTextContent("33.3%");
    expect(within(disk).getByRole("progressbar", { name: "Usage of /data" })).toBeInTheDocument();
    const nic = within(screen.getByRole("table", { name: "Network" })).getAllByRole("row")[1];
    expect(nic).toHaveTextContent("eth0");
    expect(nic).toHaveTextContent("3.4 MB/s");

    // Latency means nothing for a server monitor: no response-time chart,
    // whose 24 hours would have no checks, and no average.
    await waitFor(() => expect(within(screen.getByRole("region", { name: "Uptime" })).getByText("100%")).toBeInTheDocument());
    expect(screen.queryByText("No checks in this range.")).not.toBeInTheDocument();
    expect(screen.queryByText(/on average/)).not.toBeInTheDocument();
    expect(count(calls, "/api/monitors/1/server-metrics?range=24h")).toBe(1);

    // A new check brings new metrics.
    act(() =>
      FakeEventSource.latest().send(
        "check_result",
        JSON.stringify({ monitor_id: 1, location: "4", checked_at: new Date().toISOString(), status: "up", latency_ms: null, message: "" }),
      ),
    );
    await waitFor(() => expect(count(calls, "/api/monitors/1/server-metrics?range=24h")).toBe(2));
  });

  it("says when a server monitor has no metrics yet", async () => {
    const { data } = mockBackend(SERVER);
    data.serverLatest = null;
    renderWithProviders(<MonitorDetail id="1" />);
    expect(await screen.findByText("No metrics yet. The agent sends them with its next check.")).toBeInTheDocument();
    expect(screen.queryByRole("table", { name: "Disks" })).not.toBeInTheDocument();
  });

  it("doesn't ask for server metrics of another type", async () => {
    const { calls } = mockBackend();
    renderWithProviders(<MonitorDetail id="1" />);
    await screen.findByRole("table", { name: "Latest checks" });
    expect(calls.some((c) => c.url.includes("server-metrics"))).toBe(false);
  });
});
