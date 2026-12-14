import { act, screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { PrivateScreen, PrivateScreenMonitor, PublicScreen } from "@/lib/screens";
import { FakeEventSource } from "@/test/fake-event-source";
import { renderWithProviders } from "@/test/render";

import { DisplayScreen } from "./display-screen";

const ago = (minutes: number) => new Date(Date.now() - minutes * 60_000).toISOString();

function monitor(key: number, name: string, over: Partial<PrivateScreenMonitor> = {}): PrivateScreenMonitor {
  return {
    key,
    name,
    status: "up",
    status_since: ago(60),
    type: "http",
    target: "https://example.com",
    last_checked_at: ago(1),
    last_latency_ms: 20,
    last_message: "",
    locations: [],
    ...over,
  };
}

const location = (id: string, name: string, lastStatus: "up" | "down", message = "") => ({
  location: id,
  name,
  status: lastStatus,
  offline: false,
  last_checked_at: ago(1),
  last_status: lastStatus,
  last_latency_ms: null,
  last_message: message,
});

function focus(monitors: PrivateScreenMonitor[], over: Partial<PrivateScreen> = {}): PrivateScreen {
  return {
    display: {
      slug: "noc",
      name: "NOC",
      template: "incident_focus",
      access: "token",
      theme: "dark",
      low_power: false,
      pixel_shift: false, alert: "off", alert_repeat_minutes: 0,
      dim_schedule: null,
      updated_at: ago(600),
    },
    status: "operational",
    groups: [{ name: "Web", monitors }],
    servers: [],
    incidents: [],
    maintenance: [],
    ...over,
  };
}

const window_ = (title: string, from: number, to: number, monitors: number[]) => ({
  title,
  description: "",
  starts_at: ago(-from),
  ends_at: ago(-to),
  active: from <= 0 && to > 0,
  monitors,
});

beforeEach(() => {
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
  vi.stubGlobal("fetch", vi.fn(async () => new Response("{}", { headers: { "Content-Type": "application/json" } })));
});

afterEach(() => vi.unstubAllGlobals());

const show = (initial: PrivateScreen | PublicScreen) =>
  renderWithProviders(
    <DisplayScreen
      source={initial.display.access === "token" ? { kind: "token", token: "ABC" } : { kind: "public", slug: "noc" }}
      initial={initial}
    />,
  );
const calm = () => document.querySelector("[data-calm]");
const cards = () => [...document.querySelectorAll("li[data-kind]")];

describe("incident focus", () => {
  it("is calm while all is well, with upcoming maintenance", () => {
    show(focus([monitor(0, "Website")], { maintenance: [window_("Database upgrade", 60, 120, [0])] }));
    expect(calm()).not.toBeNull();
    expect(screen.getByText("All systems operational")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Upcoming maintenance" })).toHaveTextContent("Database upgrade");
    expect(cards()).toHaveLength(0);
  });

  it("changes layout with the event that takes a monitor down", () => {
    show(focus([monitor(0, "Website"), monitor(1, "API")]));
    act(() => FakeEventSource.latest().send("monitor", JSON.stringify({ key: 1, status: "down", at: ago(2), message: "connection refused" })));
    expect(calm()).toBeNull();
    expect(cards()).toHaveLength(1);
    const card = within(cards()[0] as HTMLElement);
    expect(card.getByText("API")).toBeInTheDocument();
    expect(card.getByText("Down")).toBeInTheDocument();
    expect(card.getByText(/^for 2m/)).toBeInTheDocument();
    expect(card.getByText("connection refused")).toBeInTheDocument();
  });

  it("shows an open incident with its impact, latest update and monitors", () => {
    show(
      focus([monitor(0, "Website", { status: "degraded" })], {
        incidents: [
          {
            title: "Slow pages",
            impact: "minor",
            status: "identified",
            started_at: ago(90),
            update: { status: "identified", message: "We found the cause.", created_at: ago(5) },
            monitors: [0],
          },
        ],
      }),
    );
    expect(cards().map((c) => c.getAttribute("data-kind"))).toEqual(["incident", "monitor"]);
    const [incident, down] = cards().map((c) => within(c as HTMLElement));
    expect(incident.getByText("Minor impact")).toBeInTheDocument();
    expect(incident.getByText(/^for 1h 30m/)).toBeInTheDocument();
    expect(incident.getByText("Affects Website")).toBeInTheDocument();
    expect(incident.getByText("We found the cause.")).toBeInTheDocument();
    expect(down.getByText("Incident: Slow pages")).toBeInTheDocument();
  });

  it("names the locations that fail", () => {
    show(
      focus([
        monitor(0, "API", {
          status: "degraded",
          locations: [location("master", "", "up"), location("7", "Frankfurt", "down", "timeout")],
        }),
      ]),
    );
    const failing = screen.getByRole("list", { name: "Failing from" });
    expect(failing).toHaveTextContent("Frankfurt: timeout");
    expect(failing).not.toHaveTextContent("This server");
  });

  it("never shows errors or locations on a public display", () => {
    const leak = focus([
      monitor(0, "API", { status: "down", last_message: "secret error", locations: [location("7", "Frankfurt", "down", "secret timeout")] }),
    ]);
    // Even were the data to carry them.
    show({ ...leak, display: { ...leak.display, access: "public" } } as unknown as PublicScreen);
    expect(cards()).toHaveLength(1);
    expect(document.body).not.toHaveTextContent(/secret|Frankfurt|Failing from/);
  });

  it("shows maintenance apart, never as down", () => {
    const work = window_("Database upgrade", -10, 50, [1]);
    show(focus([monitor(0, "Website"), monitor(1, "Database", { status: "maintenance" })], { maintenance: [work] }));
    expect(calm()).not.toBeNull();
    act(() => FakeEventSource.latest().send("monitor", JSON.stringify({ key: 0, status: "down", at: ago(0) })));
    expect(cards()).toHaveLength(1);
    expect(cards()[0]).not.toHaveTextContent("Database");
    expect(screen.getByRole("region", { name: "Maintenance" })).toHaveTextContent("Database upgrade");
  });

  it("counts what doesn't fit", () => {
    show(focus(Array.from({ length: 8 }, (_, i) => monitor(i, `Service ${i}`, { status: "down" }))));
    expect(cards()).toHaveLength(6);
    expect(screen.getByText("2 more")).toBeInTheDocument();
  });
});
