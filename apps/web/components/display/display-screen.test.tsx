import { act, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { POLL_MS, SILENT_MS } from "@/hooks/use-screen";
import { HISTORY_SIZE, STALE_AFTER_MS } from "@/lib/screen-layout";
import type { PrivateScreen, PublicScreen } from "@/lib/screens";
import { FakeEventSource } from "@/test/fake-event-source";
import { renderWithProviders } from "@/test/render";

import { DisplayScreen } from "./display-screen";

const SETTINGS = {
  slug: "lobby",
  name: "Lobby",
  template: "overview",
  theme: "dark",
  low_power: false,
  pixel_shift: true, alert: "off", alert_repeat_minutes: 0,
  dim_schedule: null,
  updated_at: "2026-12-13T10:00:00Z",
} as const;

const PUBLIC: PublicScreen = {
  display: { ...SETTINGS, access: "public" },
  status: "operational",
  groups: [{ name: "Core", monitors: [{ key: 0, name: "API", status: "up", status_since: null }, { key: 1, name: "DB", status: "up", status_since: null }] }],
  servers: [{ key: 0, name: "web-01", status: "online" }],
  incidents: [],
  maintenance: [],
};

const PRIVATE: PrivateScreen = {
  display: { ...SETTINGS, access: "token" },
  status: "partial_outage",
  groups: [
    {
      name: "",
      monitors: [
        {
          key: 0,
          name: "API",
          status: "down",
          status_since: "2026-12-13T09:00:00Z",
          type: "http",
          target: "https://intranet.example/health",
          last_checked_at: "2026-12-13T09:59:00Z",
          last_latency_ms: null,
          last_message: "connection refused",
          locations: [],
        },
        {
          key: 1,
          name: "Web",
          status: "up",
          status_since: "2026-12-13T09:00:00Z",
          type: "http",
          target: "https://www.example",
          last_checked_at: "2026-12-13T09:59:00Z",
          last_latency_ms: 87,
          last_message: "",
          locations: [],
        },
      ],
    },
  ],
  servers: [],
  incidents: [],
  maintenance: [],
};

let reads: unknown[];
let failing: boolean;

function json(body: unknown, headers: Record<string, string> = {}) {
  return new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json", ...headers } });
}

beforeEach(() => {
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
  reads = [];
  failing = false;
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => {
      if (failing) throw new TypeError("Failed to fetch");
      const next = reads.shift();
      if (next === undefined) return new Response(JSON.stringify({ error: "gone" }), { status: 404 });
      return json(next, { "X-Statusly-Version": "v1" });
    }),
  );
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const tiles = () => screen.getAllByRole("listitem").map((li) => li.getAttribute("data-kind") + ":" + li.getAttribute("data-key"));

describe("DisplayScreen", () => {
  it("shows a public display and applies its stream's events, problems first", async () => {
    renderWithProviders(<DisplayScreen source={{ kind: "public", slug: "lobby" }} initial={PUBLIC} />);
    expect(screen.getByRole("heading", { name: "Lobby" })).toBeInTheDocument();
    expect(screen.getByText("All systems operational")).toBeInTheDocument();
    expect(tiles()).toEqual(["monitor:0", "monitor:1", "server:0"]);
    const es = FakeEventSource.latest();
    expect(es.url).toBe("/api/public/displays/lobby/events");

    // The data is as new as the display: no read.
    act(() => es.send("hello", JSON.stringify({ updated_at: SETTINGS.updated_at, version: "v1" })));
    expect(fetch).not.toHaveBeenCalled();
    expect(screen.getByRole("img", { name: "Live" })).toBeInTheDocument();

    // A monitor that goes down moves to the top and gets bigger.
    act(() => es.send("monitor", JSON.stringify({ key: 1, status: "down", at: "2026-12-13T10:01:00Z" })));
    expect(screen.getByText("Some systems are down")).toBeInTheDocument();
    expect(tiles()).toEqual(["monitor:1", "monitor:0", "server:0"]);
    expect(screen.getAllByRole("listitem")[0]).toHaveAttribute("data-big");
    act(() => es.send("server", JSON.stringify({ key: 0, status: "offline", from: "online", at: "2026-12-13T10:01:00Z" })));
    expect(screen.getByText("Offline")).toBeInTheDocument();
    expect(tiles()).toEqual(["monitor:1", "server:0", "monitor:0"]);
  });

  it("shows a token display's details, read through its token", () => {
    renderWithProviders(<DisplayScreen source={{ kind: "token", token: "ABC" }} initial={PRIVATE} />);
    expect(FakeEventSource.latest().url).toBe("/api/display-token/ABC/events");
    expect(screen.getByText("connection refused")).toBeInTheDocument();
    expect(screen.getByText("87 ms")).toBeInTheDocument();
  });

  it("shows open incidents and maintenance, and reads them again when they change", async () => {
    const now = Date.now();
    const initial: PublicScreen = {
      ...PUBLIC,
      status: "partial_outage",
      incidents: [
        {
          title: "Database slow",
          impact: "major",
          status: "identified",
          started_at: "2026-12-13T09:30:00Z",
          update: { status: "identified", message: "A **bad** index.", created_at: "2026-12-13T09:40:00Z" },
          monitors: [1],
        },
      ],
      maintenance: [
        {
          title: "Upgrade",
          description: "",
          starts_at: new Date(now - 60_000).toISOString(),
          ends_at: new Date(now + 3_600_000).toISOString(),
          active: true,
          monitors: [0],
        },
      ],
    };
    reads.push({ ...initial, status: "operational", incidents: [] });
    renderWithProviders(<DisplayScreen source={{ kind: "public", slug: "lobby" }} initial={initial} />);
    const notices = screen.getByRole("complementary", { name: "Incidents and maintenance" });
    expect(within(notices).getByRole("heading", { name: "Database slow" })).toBeInTheDocument();
    expect(within(notices).getByText("Major impact")).toBeInTheDocument();
    expect(within(notices).getByText("Affects DB")).toBeInTheDocument();
    expect(within(notices).getByText("bad")).toBeInTheDocument();
    expect(within(notices).getByText(/^In progress until/)).toBeInTheDocument();
    expect(screen.getByRole("img", { name: "Open incident" })).toBeInTheDocument();

    act(() => FakeEventSource.latest().send("notices", "{}"));
    await waitFor(() => expect(screen.queryByText("Database slow")).not.toBeInTheDocument());
    expect(screen.getByText("All systems operational")).toBeInTheDocument();
    expect(FakeEventSource.latest().closed).toBe(false);
  });

  it("reads the data again when the display changed", async () => {
    reads.push({ ...PUBLIC, display: { ...PUBLIC.display, name: "Hall", updated_at: "2026-12-13T11:00:00Z" } });
    renderWithProviders(<DisplayScreen source={{ kind: "public", slug: "lobby" }} initial={PUBLIC} />);
    const es = FakeEventSource.latest();
    act(() => es.send("changed", "{}"));
    expect(es.closed).toBe(true);
    expect(await screen.findByRole("heading", { name: "Hall" })).toBeInTheDocument();
    expect(fetch).toHaveBeenCalledWith("/api/public/displays/lobby", expect.anything());
    await waitFor(() => expect(FakeEventSource.all).toHaveLength(2));
  });

  it("says the link no longer works once it is revoked, never asking to sign in", async () => {
    renderWithProviders(<DisplayScreen source={{ kind: "token", token: "ABC" }} initial={PRIVATE} />);
    act(() => FakeEventSource.latest().send("changed", "{}"));
    expect(await screen.findByRole("heading", { name: "This display link no longer works" })).toBeInTheDocument();
    expect(screen.queryByText(/sign in/i)).not.toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
    expect(FakeEventSource.all).toHaveLength(1);
  });

  it("marks itself stale while the server is down, then recovers on its own", async () => {
    vi.useFakeTimers();
    renderWithProviders(<DisplayScreen source={{ kind: "public", slug: "lobby" }} initial={PUBLIC} />);
    act(() => FakeEventSource.latest().send("hello", JSON.stringify({ updated_at: SETTINGS.updated_at })));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();

    // The server stops: the stream fails and so does every read.
    failing = true;
    await act(async () => FakeEventSource.latest().fail());
    expect(screen.getByRole("img", { name: "Reconnecting" })).toBeInTheDocument();
    await act(() => vi.advanceTimersByTimeAsync(STALE_AFTER_MS + 10_000));
    expect(screen.getByRole("alert")).toHaveTextContent(/Not live: no update for 1m/);
    // It kept trying, with a back-off.
    const tries = FakeEventSource.all.length;
    expect(tries).toBeGreaterThan(2);
    expect(tries).toBeLessThan(15);

    // The server is back: the next try opens a stream, and the screen is
    // live and current again with no one touching it.
    failing = false;
    reads.push(PUBLIC, PUBLIC, PUBLIC);
    await act(() => vi.advanceTimersByTimeAsync(31_000));
    const es = FakeEventSource.latest();
    expect(es.closed).toBe(false);
    await act(async () => es.send("hello", JSON.stringify({ updated_at: SETTINGS.updated_at })));
    await act(() => vi.advanceTimersByTimeAsync(5_000));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("img", { name: "Live" })).toBeInTheDocument();
  });

  it("opens a new stream when its stream goes silent", async () => {
    vi.useFakeTimers();
    reads.push(PUBLIC, PUBLIC);
    renderWithProviders(<DisplayScreen source={{ kind: "public", slug: "lobby" }} initial={PUBLIC} />);
    const first = FakeEventSource.latest();
    act(() => first.send("hello", JSON.stringify({ updated_at: SETTINGS.updated_at })));
    // Pings keep it open.
    for (let i = 0; i < 4; i++) {
      await act(() => vi.advanceTimersByTimeAsync(25_000));
      act(() => first.send("ping", "{}"));
    }
    expect(first.closed).toBe(false);
    expect(FakeEventSource.all).toHaveLength(1);
    // Then nothing: it is taken for dead, and another opens.
    await act(() => vi.advanceTimersByTimeAsync(SILENT_MS + 20_000));
    expect(first.closed).toBe(true);
    expect(FakeEventSource.all.length).toBeGreaterThan(1);
  });

  it("loads the page again after a deploy", async () => {
    const onNewVersion = vi.fn();
    reads.push(PUBLIC);
    renderWithProviders(<DisplayScreen source={{ kind: "public", slug: "lobby" }} initial={PUBLIC} options={{ onNewVersion }} />);
    const es = FakeEventSource.latest();
    act(() => es.send("hello", JSON.stringify({ updated_at: SETTINGS.updated_at, version: "v1" })));
    act(() => es.send("hello", JSON.stringify({ updated_at: SETTINGS.updated_at, version: "v1" })));
    expect(onNewVersion).not.toHaveBeenCalled();
    act(() => es.send("hello", JSON.stringify({ updated_at: SETTINGS.updated_at, version: "v2" })));
    expect(onNewVersion).toHaveBeenCalledTimes(1);
  });

  it("polls instead of streaming in low-power mode, with nothing that moves", async () => {
    vi.useFakeTimers();
    const lowPower: PrivateScreen = { ...PRIVATE, display: { ...PRIVATE.display, low_power: true } };
    const down: PrivateScreen = {
      ...lowPower,
      groups: [{ name: "", monitors: lowPower.groups[0].monitors.map((m) => ({ ...m, status: "down", last_message: "timeout" })) }],
    };
    reads.push(lowPower, down);
    renderWithProviders(<DisplayScreen source={{ kind: "token", token: "ABC" }} initial={lowPower} />);
    await act(() => vi.advanceTimersByTimeAsync(10));
    expect(FakeEventSource.all).toHaveLength(0);
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(screen.getByText("Low-power mode")).toBeInTheDocument();
    expect(document.querySelector(".animate-ping")).toBeNull();
    expect(document.querySelector("[data-low-power]")).not.toBeNull();

    await act(() => vi.advanceTimersByTimeAsync(POLL_MS));
    expect(fetch).toHaveBeenCalledTimes(2);
    expect(screen.getAllByText("timeout")).toHaveLength(2);
  });

  it("keeps bounded state and leaves nothing running after hours of updates", async () => {
    vi.useFakeTimers();
    // The reads every ten minutes.
    reads.push(...Array.from({ length: 20 }, () => PRIVATE));
    const { unmount } = renderWithProviders(<DisplayScreen source={{ kind: "token", token: "ABC" }} initial={PRIVATE} />);
    const es = FakeEventSource.latest();
    act(() => es.send("hello", JSON.stringify({ updated_at: SETTINGS.updated_at })));
    // Three hours of a check every 2 s and a ping every 25 s.
    for (let minute = 0; minute < 180; minute++) {
      act(() => {
        for (let i = 0; i < 30; i++) {
          es.send(
            "check",
            JSON.stringify({
              key: 1,
              location: "master",
              checked_at: "2026-12-13T10:00:00Z",
              status: "up",
              latency_ms: 50 + (i % 7),
              message: "",
              maintenance: false,
              monitor_down: false,
            }),
          );
        }
        es.send("ping", "{}");
      });
      await act(() => vi.advanceTimersByTimeAsync(60_000));
    }
    expect(es.closed).toBe(false);
    expect(FakeEventSource.all).toHaveLength(1);
    const line = screen.getByTestId("sparkline").querySelector("polyline");
    expect(line?.getAttribute("points")?.split(" ")).toHaveLength(HISTORY_SIZE);

    unmount();
    expect(es.closed).toBe(true);
    expect(vi.getTimerCount()).toBe(0);
  }, 20_000); // Takes ~3 s on CI runners, close to the 5 s default.

  it("dims in its dim hours while all is up and brightens at once for an outage", () => {
    // 23:30 in Amsterdam.
    vi.useFakeTimers({ now: new Date("2026-12-13T22:30:00Z") });
    const night: PublicScreen = { ...PUBLIC, display: { ...PUBLIC.display, dim_schedule: { start: "22:00", end: "07:00", time_zone: "Europe/Amsterdam" } } };
    renderWithProviders(<DisplayScreen source={{ kind: "public", slug: "lobby" }} initial={night} />);
    const es = FakeEventSource.latest();
    act(() => es.send("hello", JSON.stringify({ updated_at: SETTINGS.updated_at, version: "v1" })));
    expect(screen.getByTestId("screen-dim")).toBeInTheDocument();

    // No waiting for the clock: the event that brings the outage brightens
    // the screen.
    act(() => es.send("monitor", JSON.stringify({ key: 1, status: "down", at: "2026-12-13T22:30:01Z" })));
    expect(screen.queryByTestId("screen-dim")).not.toBeInTheDocument();
    expect(screen.getByText("Some systems are down")).toBeInTheDocument();

    // Back up, it dims again.
    act(() => es.send("monitor", JSON.stringify({ key: 1, status: "up", at: "2026-12-13T22:31:00Z" })));
    expect(screen.getByTestId("screen-dim")).toBeInTheDocument();
  });

  it("stays bright outside its dim hours", () => {
    // 12:00 in Amsterdam.
    vi.useFakeTimers({ now: new Date("2026-12-13T11:00:00Z") });
    const day: PublicScreen = { ...PUBLIC, display: { ...PUBLIC.display, dim_schedule: { start: "22:00", end: "07:00", time_zone: "Europe/Amsterdam" } } };
    renderWithProviders(<DisplayScreen source={{ kind: "public", slug: "lobby" }} initial={day} />);
    expect(screen.queryByTestId("screen-dim")).not.toBeInTheDocument();
  });
});
