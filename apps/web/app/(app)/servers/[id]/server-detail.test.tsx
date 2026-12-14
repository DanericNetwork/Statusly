import { act, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { ServerSnapshot } from "@/lib/monitors";
import type { Server, ServerHistory, ServerHistoryPoint, ServerRange } from "@/lib/servers";
import { FakeEventSource } from "@/test/fake-event-source";
import { renderWithProviders } from "@/test/render";

import { ServerDetail } from "./server-detail";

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
  disks: [
    { mount: "/", fs_type: "ext4", used_bytes: 20e9, available_bytes: 80e9, total_bytes: 100e9, used_percent: 20 },
    { mount: "/data", fs_type: "ext4", used_bytes: 960e9, available_bytes: 40e9, total_bytes: 1e12, used_percent: 96 },
  ],
  interfaces: [{ name: "eth0", rx_bytes_per_second: 3_400_000, tx_bytes_per_second: 10.5 }],
};

// /data is past its own threshold of 95%.
const SERVER: Server = {
  id: 4,
  name: "Web",
  status: "online",
  last_seen_at: "2026-12-01T10:00:00Z",
  hostname: "web-1.example.com",
  os: "linux",
  arch: "amd64",
  version: "1.4.0",
  monitor: { id: 11, name: "Web health", status: "up", status_since: "2026-12-01T09:00:00Z", interval_seconds: 60 },
  thresholds: { cpu_percent: 90, memory_percent: 90, swap_percent: null, disk_percent: 85, load: null, disks: [{ mount: "/data", percent: 95 }] },
  latest: SNAPSHOT,
  breaches: [{ metric: "disk", mount: "/data", value: 96, threshold: 95 }],
};

function point(at: string, cpu: number): ServerHistoryPoint {
  return {
    at,
    samples: 1,
    cpu_percent: cpu,
    cpu_percent_max: cpu,
    load1: 0.4,
    load5: 0.3,
    load15: 0.2,
    memory_used_bytes: 1_500_000_000,
    memory_total_bytes: 4_000_000_000,
    swap_used_bytes: 0,
    swap_total_bytes: 0,
    disk_used_percent: 96,
    net_rx_bytes_per_second: 3_400_000,
    net_tx_bytes_per_second: 10.5,
  };
}

// Two samples a minute apart; the CPU goes past 90% in the second.
function history(range: ServerRange): ServerHistory {
  const at = ["2026-12-01T09:59:00Z", "2026-12-01T10:00:00Z"];
  return {
    range,
    from: "2026-12-01T09:00:00Z",
    to: "2026-12-01T10:00:30Z",
    resolution: "raw",
    series: [point(at[0], 40), point(at[1], 95)],
    disks: SNAPSHOT.disks.map((d) => ({
      mount: d.mount,
      points: at.map((a) => ({ at: a, used_percent: d.used_percent, used_percent_max: d.used_percent })),
    })),
    interfaces: [{ name: "eth0", points: at.map((a) => ({ at: a, rx_bytes_per_second: 3_400_000, tx_bytes_per_second: 10.5 })) }],
  };
}

function mockBackend(server: Server | null = SERVER) {
  const calls: string[] = [];
  const fetchMock = vi.fn(async (url: string) => {
    calls.push(url);
    const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
    if (!server) return json(404, { error: "This server doesn't exist." });
    if (url === "/api/servers/4") return json(200, { server });
    const range = /^\/api\/servers\/4\/metrics\?range=(\w+)$/.exec(url);
    if (range) {
      return server.monitor
        ? json(200, history(range[1] as ServerRange))
        : json(404, { error: "This agent has no server monitor.", code: "no_monitor" });
    }
    return json(404, { error: "Not found." });
  });
  vi.stubGlobal("fetch", fetchMock);
  return { calls };
}

const count = (calls: string[], url: string) => calls.filter((u) => u === url).length;

// The chart titled `title`, with or without a badge after it.
function chart(title: string): HTMLElement {
  const found = screen.getAllByRole("figure").find((f) => f.querySelector("figcaption")?.firstChild?.textContent === title);
  if (!found) throw new Error(`no chart titled ${title}`);
  return found;
}

beforeEach(() => {
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
});
afterEach(() => {
  vi.unstubAllGlobals();
});

describe("ServerDetail", () => {
  it("shows the host, its newest sample and a chart per mount and interface", async () => {
    mockBackend();
    renderWithProviders(<ServerDetail id="4" />);

    expect(await screen.findByRole("heading", { name: /Web/, level: 1 })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Web health" })).toHaveAttribute("href", "/monitors/11");

    const host = screen.getByRole("region", { name: "Host" });
    expect(within(host).getByText("web-1.example.com")).toBeInTheDocument();
    expect(within(host).getByText("Debian GNU/Linux 12 (bookworm)")).toBeInTheDocument();
    expect(within(host).getByText("6.1.0-18-amd64")).toBeInTheDocument();
    expect(within(host).getByText("amd64")).toBeInTheDocument();
    expect(within(host).getByText("1.4.0")).toBeInTheDocument();
    expect(within(host).getByText("60 sec")).toBeInTheDocument();

    // /data is past its threshold; / isn't.
    const disks = within(screen.getByRole("table", { name: "Disks" })).getAllByRole("row");
    expect(disks[2]).toHaveTextContent("/data");
    expect(disks[2]).toHaveTextContent("above the threshold of 95%");
    expect(disks[1]).not.toHaveTextContent("threshold");

    await waitFor(() => expect(chart("Disk /")).toBeInTheDocument());
    expect(chart("Disk /data")).toBeInTheDocument();
    expect(chart("Network eth0")).toBeInTheDocument();
  });

  it("marks swap past its threshold", async () => {
    mockBackend({
      ...SERVER,
      latest: { ...SNAPSHOT, swap_used_bytes: 1_800_000_000, swap_total_bytes: 2_000_000_000 },
      breaches: [{ metric: "swap", value: 90, threshold: 80 }],
    });
    renderWithProviders(<ServerDetail id="4" />);

    const swap = await screen.findByText("90%");
    expect(swap).toHaveClass("text-destructive");
    expect(swap).toHaveTextContent("above the threshold of 80%");
    expect(swap.parentElement).toHaveTextContent("Swap");
  });

  it("marks a chart whose line goes past its threshold", async () => {
    mockBackend();
    renderWithProviders(<ServerDetail id="4" />);
    await waitFor(() => expect(chart("Disk /data")).toBeInTheDocument());

    // The CPU's second sample (95%) is past 90%, and /data (96%) past its own 95%.
    expect(within(chart("CPU")).getByText("Above threshold")).toBeInTheDocument();
    expect(within(chart("Disk /data")).getByText("Above threshold")).toBeInTheDocument();
    // Memory (37.5%) stays under 90%, and / (20%) under 85%.
    expect(within(chart("Memory")).queryByText("Above threshold")).not.toBeInTheDocument();
    expect(within(chart("Disk /")).queryByText("Above threshold")).not.toBeInTheDocument();
  });

  it("reads the range chosen", async () => {
    const { calls } = mockBackend();
    const { user } = renderWithProviders(<ServerDetail id="4" />);
    await waitFor(() => expect(chart("Disk /")).toBeInTheDocument());
    expect(count(calls, "/api/servers/4/metrics?range=24h")).toBe(1);

    await user.click(screen.getByRole("tab", { name: "7 days" }));
    expect(screen.getByRole("tab", { name: "7 days" })).toHaveAttribute("aria-selected", "true");
    await waitFor(() => expect(count(calls, "/api/servers/4/metrics?range=7d")).toBe(1));
  });

  it("reads the server and the range shown again on a sample of its monitor", async () => {
    const { calls } = mockBackend();
    renderWithProviders(<ServerDetail id="4" />);
    await waitFor(() => expect(chart("Disk /")).toBeInTheDocument());

    const check = (monitorId: number) =>
      JSON.stringify({ monitor_id: monitorId, location: "4", checked_at: new Date().toISOString(), status: "up", latency_ms: null, message: "", maintenance: false });
    act(() => FakeEventSource.latest().send("check_result", check(12)));
    expect(count(calls, "/api/servers/4")).toBe(1);

    act(() => FakeEventSource.latest().send("check_result", check(11)));
    await waitFor(() => expect(count(calls, "/api/servers/4")).toBe(2));
    await waitFor(() => expect(count(calls, "/api/servers/4/metrics?range=24h")).toBe(2));
  });

  it("explains how to get metrics for an agent without a server monitor", async () => {
    const { calls } = mockBackend({ ...SERVER, monitor: null, thresholds: null, latest: null, breaches: [] });
    renderWithProviders(<ServerDetail id="4" />);

    expect(await screen.findByText("No metrics for this server")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to monitors" })).toHaveAttribute("href", "/monitors");
    expect(within(screen.getByRole("region", { name: "Host" })).getByText("web-1.example.com")).toBeInTheDocument();
    expect(calls.some((u) => u.includes("/metrics"))).toBe(false);
  });

  it("shows whether the host of an offline agent is still reachable", async () => {
    mockBackend({ ...SERVER, status: "offline", host_monitor_id: 9, host_status: "up", host_probe: "reachable" });
    renderWithProviders(<ServerDetail id="4" />);

    const heading = await screen.findByRole("heading", { level: 1 });
    expect(within(heading).getByText("Offline")).toBeInTheDocument();
    expect(within(heading).getByText("Host reachable")).toBeInTheDocument();
  });

  it("says so for a server that doesn't exist", async () => {
    mockBackend(null);
    renderWithProviders(<ServerDetail id="4" />);
    expect(await screen.findByText("This server doesn't exist.")).toBeInTheDocument();
  });

  it("doesn't ask the backend about an id that can't be one", () => {
    const { calls } = mockBackend();
    renderWithProviders(<ServerDetail id="abc" />);
    expect(screen.getByText("This server doesn't exist.")).toBeInTheDocument();
    expect(calls).toEqual([]);
  });
});
