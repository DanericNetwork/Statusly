import { describe, expect, it } from "vitest";

import { formField, groupWindows, initialValues, maintenanceSchema, toInput, type MaintenanceValues, type MaintenanceWindow } from "./maintenance";

function win(id: number, state: MaintenanceWindow["state"]): MaintenanceWindow {
  return {
    id,
    title: `W${id}`,
    description: "",
    recurrence: "once",
    starts_at: "2026-12-13T02:00",
    ends_at: "2026-12-13T03:00",
    duration_minutes: 60,
    weekdays: [],
    day_of_month: null,
    time_zone: "Europe/Amsterdam",
    enabled: state !== "disabled",
    notify: false,
    monitor_ids: [1],
    locations: [],
    state,
    current: null,
    next: null,
    created_at: "2026-12-01T00:00:00Z",
    updated_at: "2026-12-01T00:00:00Z",
  };
}

const values = (extra: Partial<MaintenanceValues>): MaintenanceValues => ({
  ...initialValues(null, new Date(2026, 11, 11, 10, 30)),
  title: " Upgrade ",
  time_zone: "Europe/Amsterdam",
  monitor_ids: [4],
  ...extra,
});

describe("groupWindows", () => {
  it("puts disabled windows with the upcoming ones, keeping order", () => {
    const groups = groupWindows([win(1, "past"), win(2, "disabled"), win(3, "active"), win(4, "upcoming")]);
    expect(groups.active.map((w) => w.id)).toEqual([3]);
    expect(groups.upcoming.map((w) => w.id)).toEqual([2, 4]);
    expect(groups.past.map((w) => w.id)).toEqual([1]);
  });
});

describe("toInput", () => {
  it("sends a once window by its start and end", () => {
    expect(toInput(values({ starts_at: "2026-12-13T02:00", ends_at: "2026-12-13T03:00" }))).toEqual({
      title: "Upgrade",
      description: "",
      recurrence: "once",
      starts_at: "2026-12-13T02:00",
      ends_at: "2026-12-13T03:00",
      weekdays: [],
      day_of_month: null,
      time_zone: "Europe/Amsterdam",
      enabled: true,
      notify: false,
      monitor_ids: [4],
      locations: [],
    });
  });

  it("sends a weekly window by its first day, time, duration and sorted days", () => {
    const input = toInput(
      values({ recurrence: "weekly", start_date: "2026-12-13", start_time: "02:00", duration_minutes: 90, weekdays: ["6", "0"] }),
    );
    expect(input).toMatchObject({ starts_at: "2026-12-13T02:00", duration_minutes: 90, weekdays: [0, 6], day_of_month: null });
    expect(input).not.toHaveProperty("ends_at");
  });

  it("sends the day of the month only for a monthly window", () => {
    expect(toInput(values({ recurrence: "monthly", day_of_month: 31, weekdays: ["1"] }))).toMatchObject({ day_of_month: 31, weekdays: [] });
    expect(toInput(values({ recurrence: "daily", day_of_month: 31 }))).toMatchObject({ day_of_month: null, weekdays: [] });
  });
});

describe("maintenanceSchema", () => {
  const issues = (v: MaintenanceValues) => {
    const result = maintenanceSchema.safeParse(v);
    return result.success ? {} : Object.fromEntries(result.error.issues.map((i) => [i.path.join("."), i.message]));
  };

  it("needs an end after the start for a once window", () => {
    expect(issues(values({ starts_at: "2026-12-13T03:00", ends_at: "2026-12-13T02:00" }))).toEqual({ ends_at: "maintenanceEndBeforeStart" });
  });

  it("keeps a duration within the repeat period", () => {
    expect(issues(values({ recurrence: "daily", duration_minutes: 1441 }))).toEqual({ duration_minutes: "maintenanceDurationRange" });
    expect(issues(values({ recurrence: "weekly", duration_minutes: 1441, weekdays: ["1"] }))).toEqual({});
  });

  it("needs weekdays for a weekly window, and something to cover", () => {
    expect(issues(values({ recurrence: "weekly", monitor_ids: [] }))).toEqual({
      weekdays: "maintenanceWeekdaysRequired",
      monitor_ids: "maintenanceCoverageRequired",
    });
    expect(issues(values({ monitor_ids: [], locations: ["master"] }))).toEqual({});
  });
});

describe("formField", () => {
  it("puts start and end errors on the fields the recurrence shows", () => {
    expect(formField("starts_at", "once")).toBe("starts_at");
    expect(formField("starts_at", "weekly")).toBe("start_date");
    expect(formField("duration_minutes", "once")).toBe("ends_at");
    expect(formField("ends_at", "daily")).toBe("duration_minutes");
    expect(formField("weekdays", "weekly")).toBe("weekdays");
    expect(formField("other", "weekly")).toBeUndefined();
  });
});
