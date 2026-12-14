import { act, render, screen } from "@testing-library/react";
import { NextIntlClientProvider } from "next-intl";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import en from "@/messages/en.json";
import type { AnyScreen } from "@/lib/screens";

import { ALERT_MS, ScreenAlert } from "./screen-alert";

function data(status: string, settings: { alert?: string; repeat?: number; lowPower?: boolean } = {}): AnyScreen {
  const { alert = "banner", repeat = 0, lowPower = false } = settings;
  return {
    display: { alert, alert_repeat_minutes: repeat, low_power: lowPower },
    status: "operational",
    groups: [{ name: "Core", monitors: [{ key: 0, name: "API", status, status_since: "2026-01-01T10:00:00Z" }] }],
    servers: [],
    incidents: [],
    maintenance: [],
  } as unknown as AnyScreen;
}

const view = (s: AnyScreen) => (
  <NextIntlClientProvider locale="en" messages={en} timeZone="UTC">
    <ScreenAlert screens={[s]} memory="test" />
  </NextIntlClientProvider>
);

const wait = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));

beforeEach(() => {
  vi.useFakeTimers();
  window.localStorage.clear();
});
afterEach(() => {
  vi.useRealTimers();
});

describe("ScreenAlert", () => {
  it("shows the banner for a new outage, then settles", async () => {
    const r = render(view(data("up")));
    await wait(10);
    expect(screen.queryByRole("alert")).toBeNull();
    r.rerender(view(data("down")));
    await wait(10);
    expect(screen.getByTestId("screen-alert-banner")).toHaveTextContent("API is down");
    await wait(ALERT_MS.banner);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("does not play again after a reload during the outage", async () => {
    const first = render(view(data("up")));
    await wait(10);
    first.rerender(view(data("down")));
    await wait(10);
    first.unmount();
    render(view(data("down")));
    await wait(10);
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("clears on recovery", async () => {
    const r = render(view(data("up")));
    await wait(10);
    r.rerender(view(data("down")));
    await wait(10);
    r.rerender(view(data("up")));
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("repeats while the outage lasts", async () => {
    const r = render(view(data("up", { repeat: 1 })));
    await wait(10);
    r.rerender(view(data("down", { repeat: 1 })));
    await wait(10);
    await wait(ALERT_MS.banner);
    expect(screen.queryByRole("alert")).toBeNull();
    await wait(55_000);
    expect(screen.getByRole("alert")).toBeInTheDocument();
  });

  it("pulses, holding still on a low-power display", async () => {
    const settings = { alert: "pulse", lowPower: true };
    const r = render(view(data("up", settings)));
    await wait(10);
    r.rerender(view(data("down", settings)));
    await wait(10);
    expect(screen.getByTestId("screen-alert-pulse")).toHaveAttribute("data-still");
  });

  it("stays quiet when alerts are off", async () => {
    const r = render(view(data("up", { alert: "off" })));
    await wait(10);
    r.rerender(view(data("down", { alert: "off" })));
    await wait(10);
    expect(screen.queryByRole("alert")).toBeNull();
  });
});
