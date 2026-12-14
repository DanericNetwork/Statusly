import { act, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { SERVER_READ_MS } from "@/hooks/use-screen";
import type { PrivateScreen, PrivateScreenServer } from "@/lib/screens";
import { FakeEventSource } from "@/test/fake-event-source";
import { renderWithProviders } from "@/test/render";

import { DisplayScreen } from "./display-screen";

function server(key: number, name: string, over: Partial<PrivateScreenServer> = {}, at = "2026-12-13T10:00:00Z", cpu = 20) {
  return {
    key,
    name,
    status: "online",
    last_seen_at: at,
    hostname: name,
    os: "linux",
    arch: "amd64",
    latest: {
      checked_at: at,
      cpu_percent: cpu,
      load1: 0.5,
      memory_used_bytes: 85,
      memory_total_bytes: 100,
      uptime_seconds: 100,
      disks: [{ mount: "/", used_percent: 95 }],
    },
    breaches: [],
    thresholds: { cpu_percent: 90, memory_percent: 90, swap_percent: null, disk_percent: 90, disks: [] },
    monitors: [{ name: "Postgres", status: "up" }],
    ...over,
  } satisfies PrivateScreenServer;
}

function wall(servers: PrivateScreenServer[], lowPower = false): PrivateScreen {
  return {
    display: {
      slug: "noc",
      name: "NOC",
      template: "server_wall",
      access: "token",
      theme: "dark",
      low_power: lowPower,
      pixel_shift: false, alert: "off", alert_repeat_minutes: 0,
      dim_schedule: null,
      updated_at: "2026-12-13T10:00:00Z",
    },
    status: "unknown",
    groups: [],
    servers,
    incidents: [],
    maintenance: [],
  };
}

let reads: PrivateScreen[];

beforeEach(() => {
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
  reads = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(JSON.stringify(reads.shift()), { headers: { "Content-Type": "application/json" } })),
  );
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const names = () => [...document.querySelectorAll("li[data-level]")].map((li) => li.querySelector("span.truncate")?.textContent);
const tileOf = (name: string) => screen.getByText(name).closest("li")!;
const show = (initial: PrivateScreen) =>
  renderWithProviders(<DisplayScreen source={{ kind: "token", token: "ABC" }} initial={initial} />);

describe("server wall", () => {
  it("shows a tile per server with its metrics and monitors", () => {
    show(wall([server(0, "web-01")]));
    const tile = tileOf("web-01");
    expect(tile.querySelector('[data-metric="cpu"]')).toHaveAttribute("data-level", "ok");
    expect(tile.querySelector('[data-metric="memory"]')).toHaveAttribute("data-level", "amber");
    expect(tile.querySelector('[data-metric="disk"]')).toHaveAttribute("data-level", "red");
    expect(within(tile).getByText("Postgres")).toBeInTheDocument();
    expect(within(tile).getByText("Online")).toBeInTheDocument();
  });

  it("turns a server that goes offline red and moves it up at once, then says when it was last seen", async () => {
    vi.useFakeTimers({ now: new Date("2026-12-13T10:05:00Z") });
    const ok = { latest: { ...server(0, "x").latest!, disks: [] } };
    const initial = wall([server(0, "web-01", ok), server(1, "db-01", ok)]);
    reads.push(wall([server(0, "web-01", ok), server(1, "db-01", { ...ok, status: "offline" })]));
    show(initial);
    expect(tileOf("db-01")).not.toHaveAttribute("data-level", "red");
    expect(screen.getByText("All systems operational")).toBeInTheDocument();

    act(() =>
      FakeEventSource.latest().send(
        "server",
        JSON.stringify({ key: 1, status: "offline", from: "online", at: "2026-12-13T10:05:00Z" }),
      ),
    );
    expect(tileOf("db-01")).toHaveAttribute("data-level", "red");
    expect(names()).toEqual(["db-01", "web-01"]);
    expect(screen.getByText("Some systems are down")).toBeInTheDocument();

    await act(() => vi.advanceTimersByTimeAsync(10));
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(tileOf("db-01")).toHaveTextContent(/Offline · last seen 5m( 0s)? ago/);
  });

  it("reads new samples at most every ten seconds and draws their trend", async () => {
    vi.useFakeTimers();
    show(wall([server(0, "web-01")]));
    expect(screen.queryByTestId("sparkline")).toBeNull();
    reads.push(wall([server(0, "web-01", {}, "2026-12-13T10:01:00Z", 40)]), wall([server(0, "web-01", {}, "2026-12-13T10:02:00Z", 60)]));
    const sample = () => act(() => FakeEventSource.latest().send("server_sample", JSON.stringify({ key: 0 })));

    sample();
    await act(() => vi.advanceTimersByTimeAsync(10));
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("sparkline")).toBeInTheDocument();

    sample();
    sample();
    await act(() => vi.advanceTimersByTimeAsync(SERVER_READ_MS / 2));
    expect(fetch).toHaveBeenCalledTimes(1);
    await act(() => vi.advanceTimersByTimeAsync(SERVER_READ_MS));
    expect(fetch).toHaveBeenCalledTimes(2);
  });

  it("leaves the trend out in low-power mode", async () => {
    vi.useFakeTimers();
    reads.push(wall([server(0, "web-01", {}, "2026-12-13T10:01:00Z", 40)], true));
    show(wall([server(0, "web-01")], true));
    await act(() => vi.advanceTimersByTimeAsync(10));
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(screen.queryByTestId("sparkline")).toBeNull();
  });
});
