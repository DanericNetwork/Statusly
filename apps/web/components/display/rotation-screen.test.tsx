import { act, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { RotationScreenData } from "@/lib/rotations";
import type { PublicScreen } from "@/lib/screens";
import { FakeEventSource } from "@/test/fake-event-source";
import { renderWithProviders } from "@/test/render";

import { RotationScreen } from "./rotation-screen";

const UPDATED = "2026-12-13T10:00:00Z";

function display(slug: string, name: string, template = "overview"): PublicScreen {
  return {
    display: {
      slug,
      name,
      template,
      access: "public",
      theme: "dark",
      low_power: false,
      pixel_shift: false, alert: "off", alert_repeat_minutes: 0,
      dim_schedule: null,
      updated_at: UPDATED,
    },
    status: "operational",
    groups: [{ name: "Core", monitors: [{ key: 0, name: `${name} API`, status: "up", status_since: null }] }],
    servers: [],
    incidents: [],
    maintenance: [],
  };
}

function rotation(stop: boolean): RotationScreenData {
  return {
    rotation: { slug: "office", name: "Office", access: "public", stop_on_problem: stop, updated_at: UPDATED },
    screens: [
      { seconds: 10, screen: display("lobby", "Lobby") },
      { seconds: 20, screen: display("noc", "NOC") },
      { seconds: 30, screen: display("ops", "Ops", "incident_focus") },
    ],
  };
}

let data: RotationScreenData;

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date"] });
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
  data = rotation(true);
  vi.stubGlobal(
    "fetch",
    vi.fn(
      async () =>
        new Response(JSON.stringify(data), { status: 200, headers: { "Content-Type": "application/json", "X-Statusly-Version": "v1" } }),
    ),
  );
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

// The name of the display on screen: the shell's heading, or incident
// focus's own while all is well.
const shown = () => screen.getAllByRole("heading", { level: 1 })[0].textContent;
const place = () => screen.getByTestId("rotation-place");

function hello(es: FakeEventSource) {
  act(() => es.send("hello", JSON.stringify({ updated_at: UPDATED, version: "v1" })));
}

async function wait(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

// Lets ms pass with the server's keep-alive pings, every 25 s.
async function waitLive(es: FakeEventSource, ms: number) {
  for (let left = ms; left > 0; left -= 25_000) {
    act(() => es.send("ping", "{}"));
    await wait(Math.min(left, 25_000));
  }
}

describe("RotationScreen", () => {
  // Hours of fake time take a few seconds of real time.
  it("shows its displays in turn, each for its own time, on one stream for hours", { timeout: 30_000 }, async () => {
    renderWithProviders(<RotationScreen source={{ kind: "public", slug: "office" }} initial={rotation(true)} />);
    const es = FakeEventSource.latest();
    expect(es.url).toBe("/api/public/rotations/office/events");
    hello(es);
    expect(shown()).toBe("Lobby");
    expect(place()).toHaveTextContent("Display 1 of 3");

    await wait(9_999);
    expect(shown()).toBe("Lobby");
    await wait(1);
    expect(shown()).toBe("NOC");
    expect(place()).toHaveTextContent("Display 2 of 3");
    await wait(20_000);
    expect(screen.getByTestId("rotation-place")).toHaveTextContent("Display 3 of 3");
    act(() => es.send("ping", "{}"));
    await wait(30_000);
    expect(shown()).toBe("Lobby");

    // Hours on, with the server's pings: the screen still switches, keeps
    // its one stream and reads only to resync, and every timer it started
    // is one of a few.
    await waitLive(es, 3 * 60 * 60_000);
    expect(FakeEventSource.all).toHaveLength(1);
    expect(es.closed).toBe(false);
    expect(vi.mocked(fetch).mock.calls.length).toBeLessThanOrEqual(3 * 6 + 1);
    expect(vi.getTimerCount()).toBeLessThan(10);
    // 3 hours is 180 cycles of 60 s: back at the start.
    expect(shown()).toBe("Lobby");
  });

  it("applies each event to the display it names, shown or not", async () => {
    data = rotation(false);
    renderWithProviders(<RotationScreen source={{ kind: "token", token: "ABC" }} initial={data} />);
    const es = FakeEventSource.latest();
    expect(es.url).toBe("/api/rotation-token/ABC/events");
    hello(es);

    act(() => es.send("monitor", JSON.stringify({ screen: 1, key: 0, status: "down", at: UPDATED })));
    // Without stop on problem, the rotation goes on as it was.
    expect(shown()).toBe("Lobby");
    expect(screen.getByText("All systems operational")).toBeInTheDocument();
    await wait(10_000);
    expect(shown()).toBe("NOC");
    expect(screen.getByText("All systems are down")).toBeInTheDocument();
    expect(FakeEventSource.all).toHaveLength(1);
  });

  it("stops on a display with a problem and goes on once it is resolved", async () => {
    renderWithProviders(<RotationScreen source={{ kind: "public", slug: "office" }} initial={rotation(true)} />);
    const es = FakeEventSource.latest();
    hello(es);
    expect(shown()).toBe("Lobby");

    // Something on the third display goes down: the screen goes there at
    // once, and stays.
    act(() => es.send("monitor", JSON.stringify({ screen: 2, key: 0, status: "down", at: UPDATED })));
    // As the backend reads it from now on.
    data = rotation(true);
    const ops = data.screens[2].screen;
    data.screens[2].screen = { ...ops, status: "major_outage", groups: [{ name: "Core", monitors: [{ ...ops.groups[0].monitors[0], status: "down" }] }] };
    expect(place()).toHaveTextContent("Held on display 3 of 3: a problem");
    expect(place()).toHaveAttribute("data-held");
    await waitLive(es, 15 * 60_000);
    expect(place()).toHaveTextContent("Held on display 3 of 3");

    // Resolved: it shows the display its full time, then goes on.
    act(() => es.send("monitor", JSON.stringify({ screen: 2, key: 0, status: "up", at: UPDATED })));
    data = rotation(true);
    expect(place()).toHaveTextContent("Display 3 of 3");
    expect(place()).not.toHaveAttribute("data-held");
    await wait(29_999);
    expect(place()).toHaveTextContent("Display 3 of 3");
    await wait(1);
    expect(shown()).toBe("Lobby");
    expect(FakeEventSource.all).toHaveLength(1);
  });

  it("stays on the display it is at when that one has a problem too", async () => {
    renderWithProviders(<RotationScreen source={{ kind: "public", slug: "office" }} initial={rotation(true)} />);
    const es = FakeEventSource.latest();
    hello(es);
    await wait(10_000);
    expect(shown()).toBe("NOC");
    act(() => es.send("monitor", JSON.stringify({ screen: 1, key: 0, status: "down", at: UPDATED })));
    act(() => es.send("monitor", JSON.stringify({ screen: 0, key: 0, status: "down", at: UPDATED })));
    expect(place()).toHaveTextContent("Held on display 2 of 3");
    // Resolved there, it goes to the first other display with a problem.
    act(() => es.send("monitor", JSON.stringify({ screen: 1, key: 0, status: "up", at: UPDATED })));
    expect(place()).toHaveTextContent("Held on display 1 of 3");
  });

  it("says so when it has no displays", () => {
    renderWithProviders(
      <RotationScreen source={{ kind: "public", slug: "office" }} initial={{ ...rotation(true), screens: [] }} />,
    );
    expect(screen.getByRole("heading", { name: "Office" })).toBeInTheDocument();
    expect(screen.getByText("This rotation has no displays to show yet.")).toBeInTheDocument();
  });
});
