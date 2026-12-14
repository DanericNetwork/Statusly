import { describe, expect, it } from "vitest";

import { accessCookies, overallStatus } from "./public-status";

describe("overallStatus", () => {
  it("is unknown while no monitor is up, down or degraded", () => {
    expect(overallStatus([])).toBe("unknown");
    expect(overallStatus(["pending", "paused", "maintenance"])).toBe("unknown");
  });

  it("is operational while every known monitor is up", () => {
    expect(overallStatus(["up", "up", "pending", "maintenance"])).toBe("operational");
  });

  it("is degraded while some monitors are degraded and none is down", () => {
    expect(overallStatus(["up", "degraded"])).toBe("degraded");
    expect(overallStatus(["degraded", "paused"])).toBe("degraded");
  });

  it("is a partial outage when some known monitors are down", () => {
    expect(overallStatus(["up", "down"])).toBe("partial_outage");
    expect(overallStatus(["degraded", "down"])).toBe("partial_outage");
  });

  it("is a major outage when every known monitor is down", () => {
    expect(overallStatus(["down", "down", "pending"])).toBe("major_outage");
  });
});

describe("accessCookies", () => {
  it("keeps only the access cookies of protected pages", () => {
    expect(
      accessCookies("statusly_session=SESSION; statusly_status_3=A; __Host-statusly_status_12=B; statusly_status_x=C; other=1"),
    ).toBe("statusly_status_3=A; __Host-statusly_status_12=B");
    expect(accessCookies("statusly_session=SESSION")).toBeUndefined();
    expect(accessCookies(null)).toBeUndefined();
  });
});
