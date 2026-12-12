import { describe, expect, it } from "vitest";

import { formatBytes, isRunning, restoreShare } from "./restore";

describe("restoreShare", () => {
  it("counts each step the same and moves within the copy", () => {
    expect(restoreShare(undefined)).toBe(0);
    expect(restoreShare({ step: "prepare", tables_done: 0, tables: 10 })).toBe(0);
    expect(restoreShare({ step: "copy", tables_done: 5, tables: 10 })).toBeCloseTo(1.5 / 6);
    expect(restoreShare({ step: "finish", tables_done: 10, tables: 10 })).toBeCloseTo(5 / 6);
  });
});

describe("formatBytes", () => {
  it("picks the unit", () => {
    expect(formatBytes(512, "en")).toBe("512 byte");
    expect(formatBytes(1_400_000, "en")).toBe("1.4 MB");
    expect(formatBytes(2_500_000_000, "en")).toBe("2.5 GB");
  });
});

describe("isRunning", () => {
  it("is true while the backend checks or restores", () => {
    expect(isRunning({ state: "checking" })).toBe(true);
    expect(isRunning({ state: "restoring" })).toBe(true);
    expect(isRunning({ state: "checked" })).toBe(false);
  });
});
