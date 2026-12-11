// The setup wizard's API (internal/setup). Every call but the status sends
// the setup token in X-Setup-Token; the browser keeps the token in
// sessionStorage, so it ends with the tab.

import { z } from "zod";

import { request } from "./api";
import { email, newPassword, type User } from "./auth";
import type { SettingInfo, SettingValue, TestResult } from "./settings";

export type StepStatus = "green" | "amber" | "red";

export type Checks = { version: string; database: boolean; migrations: boolean };

export type StepView = {
  name: string;
  status: StepStatus;
  optional: boolean;
  skipped: boolean;
  settings?: SettingInfo[];
  tests?: string[];
  checks?: Checks;
};

export type Overview = { current_step: string; steps: StepView[] };

export type SetupStatus = { completed: boolean; token_from_env: boolean };

// The built-in steps. Integrations go between site and review.
export const STEP_TOKEN = "token";
export const STEP_ADMIN = "admin";
export const STEP_SITE = "site";
export const STEP_REVIEW = "review";

const TOKEN_KEY = "statusly.setup_token";

export function storedToken(): string | null {
  return sessionStorage.getItem(TOKEN_KEY);
}

export function storeToken(token: string) {
  sessionStorage.setItem(TOKEN_KEY, token);
}

export function forgetToken() {
  sessionStorage.removeItem(TOKEN_KEY);
}

function call<T>(method: string, url: string, token: string, body?: unknown): Promise<T> {
  return request<T>(method, url, { "X-Setup-Token": token }, body);
}

export function getSetupStatus(): Promise<SetupStatus> {
  return request<SetupStatus>("GET", "/api/setup/status");
}

// Also checks the token: a wrong one answers 401.
export function getOverview(token: string): Promise<Overview> {
  return call<Overview>("GET", "/api/setup", token);
}

export const adminSchema = z
  .object({ email, password: newPassword, password_confirm: z.string() })
  .refine((v) => v.password === v.password_confirm, { message: "passwordsDiffer", path: ["password_confirm"] });

export type AdminValues = z.infer<typeof adminSchema>;

// Makes the first admin and signs this browser in as them.
export function createAdmin(token: string, values: AdminValues) {
  return call<{ user: User; csrf_token: string }>("PUT", `/api/setup/steps/${STEP_ADMIN}`, token, values);
}

export function saveStep(token: string, step: string, settings: Record<string, SettingValue | null>) {
  return call<StepView>("PUT", `/api/setup/steps/${encodeURIComponent(step)}`, token, { settings });
}

export function skipStep(token: string, step: string) {
  return call<StepView>("POST", `/api/setup/steps/${encodeURIComponent(step)}/skip`, token);
}

export function runTest(token: string, name: string) {
  return call<TestResult>("POST", `/api/setup/test/${encodeURIComponent(name)}`, token);
}

export function finishSetup(token: string) {
  return call<{ completed: true }>("POST", "/api/setup/finish", token);
}
