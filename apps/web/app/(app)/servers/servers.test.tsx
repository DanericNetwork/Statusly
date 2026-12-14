import { act, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { ServerSnapshot } from "@/lib/monitors";
import type { Server } from "@/lib/servers";
import { FakeEventSource } from "@/test/fake-event-source";
import { renderWithProviders } from "@/test/render";

import { Servers } from "./servers";

const SNAPSHOT: ServerSnapshot = {
  checked_at: "2026-12-10T10:00:00Z",
  cpu_percent: 95,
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
    { mount: "/data", fs_type: "ext4", used_bytes: 333e9, available_bytes: 667e9, total_bytes: 1e12, used_percent: 33.3 },
  ],
  interfaces: [],
};

// A busy web server past its CPU threshold.
const WEB: Server = {
  id: 4,
  name: "Web",
  status: "online",
  last_seen_at: "2026-12-10T10:00:00Z",
  hostname: "web-1.example.com",
  os: "linux",
  arch: "amd64",
  version: "1.4.0",
  monitor: { id: 11, name: "Web health", status: "up", status_since: "2026-12-10T09:00:00Z", interval_seconds: 60 },
  thresholds: { cpu_percent: 90, memory_percent: 90, swap_percent: null, disk_percent: 85, load: null, disks: [] },
  latest: SNAPSHOT,
  breaches: [{ metric: "cpu", value: 95, threshold: 90 }],
};

// An agent that runs checks but has no server monitor.
const PROBE: Server = {
  ...WEB,
  id: 5,
  name: "Probe",
  hostname: "probe.example.com",
  monitor: null,
  thresholds: null,
  latest: null,
  breaches: [],
};

// The backend's server list. While `held`, answers wait until released.
function mockBackend(servers: Server[]) {
  const calls: string[] = [];
  const created: unknown[] = [];
  let gate: Promise<void> | null = null;
  const fetchMock = vi.fn(async (url: string, init: RequestInit = {}) => {
    calls.push(url);
    if (gate) await gate;
    if (url === "/api/servers") return new Response(JSON.stringify({ servers }), { status: 200 });
    if (url === "/api/auth/csrf") return new Response(JSON.stringify({ csrf_token: "csrf" }), { status: 200 });
    if (init.method === "POST" && url === "/api/monitors") {
      created.push(JSON.parse(init.body as string));
      return new Response(JSON.stringify({ monitor: { id: 12 } }), { status: 201 });
    }
    return new Response(JSON.stringify({ error: "Not found." }), { status: 404 });
  });
  vi.stubGlobal("fetch", fetchMock);
  return {
    calls,
    created,
    // Holds the answers from now on; the function returned releases them.
    hold() {
      const { promise, resolve } = Promise.withResolvers<void>();
      gate = promise;
      return () => {
        gate = null;
        resolve();
      };
    },
  };
}

const reads = (calls: string[]) => calls.filter((u) => u === "/api/servers").length;

function checkResult(monitorId: number) {
  return JSON.stringify({ monitor_id: monitorId, location: "4", checked_at: new Date().toISOString(), status: "up", latency_ms: null, message: "", maintenance: false });
}

beforeEach(() => {
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
});
afterEach(() => {
  vi.unstubAllGlobals();
});

describe("Servers", () => {
  it("lists every server, marking the thresholds it is past", async () => {
    mockBackend([PROBE, WEB]);
    renderWithProviders(<Servers />);

    const web = (await screen.findByRole("link", { name: "Web" })).closest("tr")!;
    expect(screen.getByRole("link", { name: "Web" })).toHaveAttribute("href", "/servers/4");
    expect(web).toHaveTextContent("web-1.example.com");
    expect(web).toHaveTextContent("1 threshold breached");
    expect(within(web).getByText("Up")).toBeInTheDocument();
    const cpu = within(web).getByText("95%");
    expect(cpu).toHaveClass("text-destructive");
    expect(cpu).toHaveTextContent("above the threshold of 90%");
    // Memory isn't past its threshold, and the fullest disk shows with its mount.
    expect(within(web).getByText("37.5%")).not.toHaveClass("text-destructive");
    expect(within(web).getByText("33.3%")).not.toHaveClass("text-destructive");
    expect(web).toHaveTextContent("/data");
    expect(web).toHaveTextContent("3d 4h");

    const probe = screen.getByRole("link", { name: "Probe" }).closest("tr")!;
    expect(probe).toHaveTextContent("No metrics");
    expect(within(probe).getByRole("button", { name: "Monitor this server" })).toBeInTheDocument();
    expect(within(web).queryByRole("button", { name: "Monitor this server" })).not.toBeInTheDocument();
    expect(probe).not.toHaveTextContent("breached");
  });

  it("adds a server monitor with the default thresholds in one click", async () => {
    const backend = mockBackend([PROBE]);
    const { user } = renderWithProviders(<Servers />);

    await user.click(await screen.findByRole("button", { name: "Monitor this server" }));

    await waitFor(() => expect(backend.created).toHaveLength(1));
    expect(backend.created[0]).toEqual({
      name: "Probe",
      type: "server",
      config: {
        cpu_percent: 90,
        memory_percent: 90,
        swap_percent: 0,
        disk_percent: 90,
        load: 0,
        disks: [],
        alerts: {
          cpu: { action: "notify", for_minutes: 5 },
          memory: { action: "notify", for_minutes: 5 },
          swap: { action: "off", for_minutes: 5 },
          disk: { action: "notify", for_minutes: 0 },
          load: { action: "off", for_minutes: 5 },
        },
        notify_reboot: true,
      },
      interval_seconds: 60,
      timeout_seconds: 10,
      retries: 0,
      tags: [],
      locations: ["5"],
    });
    // The list is read again, for the new monitor.
    await waitFor(() => expect(reads(backend.calls)).toBe(2));
  });

  it("shows an agent's own state while it is offline", async () => {
    mockBackend([{ ...WEB, status: "offline", breaches: [] }]);
    renderWithProviders(<Servers />);
    const web = (await screen.findByRole("link", { name: "Web" })).closest("tr")!;
    expect(within(web).getByText("Offline")).toBeInTheDocument();
    expect(within(web).queryByText("Up")).not.toBeInTheDocument();
  });

  it("reads the list again on a sample of a listed server, without piling up reads", async () => {
    const backend = mockBackend([PROBE, WEB]);
    renderWithProviders(<Servers />);
    await screen.findByRole("link", { name: "Web" });
    expect(reads(backend.calls)).toBe(1);

    // Another monitor's check changes nothing here.
    act(() => FakeEventSource.latest().send("check_result", checkResult(99)));
    expect(reads(backend.calls)).toBe(1);

    const release = backend.hold();
    act(() => FakeEventSource.latest().send("check_result", checkResult(11)));
    expect(reads(backend.calls)).toBe(2);
    // Events while that read runs lead to one more read after it, not three.
    act(() => {
      FakeEventSource.latest().send("check_result", checkResult(11));
      FakeEventSource.latest().send("monitor_state", JSON.stringify({ monitor_id: 11, from: "up", to: "down", at: new Date().toISOString(), message: "" }));
      FakeEventSource.latest().send("agent_state", JSON.stringify({ agent_id: 5, name: "Probe", from: "online", to: "offline", at: new Date().toISOString() }));
    });
    expect(reads(backend.calls)).toBe(2);
    await act(async () => release());
    await waitFor(() => expect(reads(backend.calls)).toBe(3));
    await act(async () => {});
    expect(reads(backend.calls)).toBe(3);
  });

  it("explains what a server is when there are none", async () => {
    mockBackend([]);
    renderWithProviders(<Servers />);
    expect(await screen.findByText("No servers yet")).toBeInTheDocument();
  });
});
