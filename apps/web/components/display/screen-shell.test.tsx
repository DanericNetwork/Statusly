import { act, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { SHIFT_STEP_MS } from "@/lib/burn-in";
import type { PublicScreen } from "@/lib/screens";
import { renderWithProviders } from "@/test/render";

import { ScreenShell } from "./screen-shell";

const SCREEN: PublicScreen = {
  display: {
    slug: "lobby",
    name: "Lobby",
    template: "overview",
    access: "public",
    theme: "dark",
    low_power: false,
    pixel_shift: true, alert: "off", alert_repeat_minutes: 0,
    dim_schedule: null,
    updated_at: "2026-12-13T10:00:00Z",
  },
  status: "operational",
  groups: [{ name: "", monitors: [{ key: 0, name: "API", status: "up", status_since: null }] }],
  servers: [],
  incidents: [],
  maintenance: [],
};

const frame = () => screen.getByTestId("screen-frame");

afterEach(() => {
  vi.useRealTimers();
});

describe("ScreenShell pixel shift", () => {
  it("never leaves the page in one place for longer than a step", async () => {
    vi.useFakeTimers({ now: new Date("2026-12-13T10:00:00Z") });
    renderWithProviders(
      <ScreenShell screen={SCREEN} live checkedAt={Date.now()}>
        <p>Body</p>
      </ScreenShell>,
    );

    // Two full cycles, a step at a time: every step moves the page.
    let last = frame().style.transform;
    expect(last).toMatch(/^translate\(-?\dpx, -?\dpx\)$/);
    const seen = new Set([last]);
    for (let step = 0; step < 48; step++) {
      await act(() => vi.advanceTimersByTimeAsync(SHIFT_STEP_MS));
      const now = frame().style.transform;
      expect(now).not.toBe(last);
      seen.add(now);
      last = now;
    }
    // It wanders, not just back and forth.
    expect(seen.size).toBeGreaterThan(12);
  });

  it("leaves the page in place when it is off", async () => {
    vi.useFakeTimers({ now: new Date("2026-12-13T10:00:00Z") });
    renderWithProviders(
      <ScreenShell screen={{ ...SCREEN, display: { ...SCREEN.display, pixel_shift: false } }} live checkedAt={Date.now()}>
        <p>Body</p>
      </ScreenShell>,
    );
    await act(() => vi.advanceTimersByTimeAsync(SHIFT_STEP_MS * 2));
    expect(frame().style.transform).toBe("");
  });
});
