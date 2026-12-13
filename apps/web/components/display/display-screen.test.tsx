import { act, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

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
  pixel_shift: true,
  dim_schedule: null,
  updated_at: "2026-12-13T10:00:00Z",
} as const;

const PUBLIC: PublicScreen = {
  display: { ...SETTINGS, access: "public" },
  status: "operational",
  groups: [{ name: "Core", monitors: [{ key: 0, name: "API", status: "up" }, { key: 1, name: "DB", status: "up" }] }],
  servers: [{ key: 0, name: "web-01", status: "online" }],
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
      ],
    },
  ],
  servers: [],
};

let reads: unknown[];

beforeEach(() => {
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
  reads = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => {
      const next = reads.shift();
      if (next === undefined) return new Response(JSON.stringify({ error: "gone" }), { status: 404 });
      return new Response(JSON.stringify(next), { status: 200, headers: { "Content-Type": "application/json" } });
    }),
  );
});

afterEach(() => vi.unstubAllGlobals());

describe("DisplayScreen", () => {
  it("shows a public display and applies its stream's events", async () => {
    renderWithProviders(<DisplayScreen source={{ kind: "public", slug: "lobby" }} initial={PUBLIC} />);
    expect(screen.getByRole("heading", { name: "Lobby" })).toBeInTheDocument();
    expect(screen.getByText("All systems operational")).toBeInTheDocument();
    const es = FakeEventSource.latest();
    expect(es.url).toBe("/api/public/displays/lobby/events");

    // The data is as new as the display: no read.
    act(() => es.send("hello", JSON.stringify({ updated_at: SETTINGS.updated_at })));
    expect(fetch).not.toHaveBeenCalled();
    expect(screen.getByRole("img", { name: "Live" })).toBeInTheDocument();

    act(() => es.send("monitor", JSON.stringify({ key: 1, status: "down", at: "2026-12-13T10:01:00Z" })));
    expect(screen.getByText("Some systems are down")).toBeInTheDocument();
    act(() => es.send("server", JSON.stringify({ key: 0, status: "offline", from: "online", at: "2026-12-13T10:01:00Z" })));
    expect(screen.getByText("Offline")).toBeInTheDocument();
  });

  it("shows a token display's details, read through its token", () => {
    renderWithProviders(<DisplayScreen source={{ kind: "token", token: "ABC" }} initial={PRIVATE} />);
    expect(FakeEventSource.latest().url).toBe("/api/display-token/ABC/events");
    expect(screen.getByText("https://intranet.example/health")).toBeInTheDocument();
    expect(screen.getByText("connection refused")).toBeInTheDocument();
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
});
