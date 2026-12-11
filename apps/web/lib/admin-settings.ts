// The admin settings API (internal/setup, admin routes). After setup, admins
// change the wizard's settings here, one tab per wizard step that saves
// settings. Reads need an admin session; writes also send the CSRF token.

import { request } from "./api";
import { change } from "./session";
import type { SettingInfo, SettingValue, TestResult } from "./settings";
import type { StepStatus } from "./setup";

export type Tab = {
  // The wizard step's name, such as "site" or "email".
  name: string;
  status: StepStatus;
  optional: boolean;
  settings: SettingInfo[];
  tests?: string[];
};

export function getSettings(): Promise<{ tabs: Tab[] }> {
  return request<{ tabs: Tab[] }>("GET", "/api/admin/settings");
}

// A null value resets a setting to its default. A 422 answer has `fields`.
export function saveTab(tab: string, settings: Record<string, SettingValue | null>): Promise<Tab> {
  return change<Tab>("PUT", `/api/admin/settings/${encodeURIComponent(tab)}`, { settings });
}

export function runTest(name: string): Promise<TestResult> {
  return change<TestResult>("POST", `/api/admin/settings/test/${encodeURIComponent(name)}`);
}
