import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetCsrfToken } from "@/lib/session";
import type { SettingInfo } from "@/lib/settings";
import type { ScheduleView } from "@/lib/transfer";
import { renderWithProviders } from "@/test/render";

import { ScheduledExportsCard } from "./scheduled-exports-card";
import { pickOption } from "@/test/select";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

function info(key: string, over: Partial<SettingInfo> = {}): SettingInfo {
  return { key, env: key.toUpperCase(), value: "", default: "", source: "default", locked: false, secret: false, ...over };
}

const SETTINGS: SettingInfo[] = [
  info("export_passphrase", { secret: true }),
  info("export_time", { value: "04:00", default: "04:00" }),
  info("export_keep", { value: 7, default: 7 }),
  info("export_include_history", { value: true, default: true }),
  info("export_schedule", { value: "off", default: "off", options: ["off", "daily", "weekly"] }),
];

const OFF: ScheduleView = { available: true, settings: SETTINGS, last_run: null, next_run: null, files: [] };

const RUNNING: ScheduleView = {
  ...OFF,
  settings: SETTINGS.map((s) =>
    s.key === "export_schedule"
      ? { ...s, value: "daily", source: "db" }
      : s.key === "export_passphrase"
        ? { ...s, value: "cor…aple", source: "db" }
        : s,
  ),
  last_run: {
    started_at: "2026-12-12T03:00:00Z",
    finished_at: "2026-12-12T03:00:05Z",
    file: null,
    size: null,
    error: "open the export directory: permission denied",
  },
  next_run: "2026-12-13T03:00:00Z",
  files: [{ name: "statusly-20261211T030000Z.statusly", size: 2_500_000, created_at: "2026-12-11T03:00:00Z" }],
};

type Call = { method: string; url: string; body: unknown };

function mockBackend(view: ScheduleView, put?: (body: unknown) => { status: number; body: unknown }) {
  const calls: Call[] = [];
  const fetchMock = vi.fn(async (url: string, init: RequestInit = {}): Promise<Response> => {
    const method = init.method ?? "GET";
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ method, url, body });
    const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
    if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
    if (url === "/api/admin/transfer/scheduled" && method === "GET") return json(200, view);
    if (url === "/api/admin/transfer/scheduled" && method === "PUT" && put) {
      const answer = put(body);
      return json(answer.status, answer.body);
    }
    return json(404, { error: "Not found." });
  });
  vi.stubGlobal("fetch", fetchMock);
  return { calls, fetchMock };
}

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  toastSuccess.mockClear();
  toastError.mockClear();
});

describe("ScheduledExportsCard", () => {
  it("turns the schedule on with a passphrase", async () => {
    const { calls } = mockBackend(OFF, () => ({ status: 200, body: RUNNING }));
    const { user } = renderWithProviders(<ScheduledExportsCard />);

    expect(await screen.findByText("The schedule is off")).toBeInTheDocument();
    expect(screen.getByText("None yet")).toBeInTheDocument();
    expect(screen.getByText("No scheduled exports yet.")).toBeInTheDocument();

    await pickOption(user, screen.getByLabelText(/^Schedule/), "Daily");
    await user.type(screen.getByLabelText(/^Passphrase/), "correct horse battery staple");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(toastSuccess).toHaveBeenCalledWith("Schedule saved."));
    const put = calls.find((c) => c.method === "PUT");
    expect(put?.body).toEqual({ settings: { export_schedule: "daily", export_passphrase: "correct horse battery staple" } });
    // The answer shows the new state: the failed run, the next one, the files.
    expect(await screen.findByText("open the export directory: permission denied")).toBeInTheDocument();
    expect(screen.queryByText("The schedule is off")).not.toBeInTheDocument();
  });

  it("puts a refused save's field errors on the inputs", async () => {
    mockBackend(OFF, () => ({
      status: 422,
      body: { error: "Check the highlighted fields.", fields: { export_passphrase: "Enter a passphrase to turn the schedule on." } },
    }));
    const { user } = renderWithProviders(<ScheduledExportsCard />);

    await pickOption(user, await screen.findByLabelText(/^Schedule/), "Daily");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("Enter a passphrase to turn the schedule on.")).toBeInTheDocument();
    expect(toastSuccess).not.toHaveBeenCalled();
  });

  it("shows a failed run and links every file", async () => {
    mockBackend(RUNNING);
    renderWithProviders(<ScheduledExportsCard />);

    const alert = await screen.findByRole("alert");
    expect(within(alert).getByText("open the export directory: permission denied")).toBeInTheDocument();
    const link = screen.getByRole("link", { name: "Download" });
    expect(link).toHaveAttribute("href", "/api/admin/transfer/scheduled/statusly-20261211T030000Z.statusly");
    expect(screen.getByText("2.5 MB")).toBeInTheDocument();
  });

  it("says when the server has no export directory", async () => {
    mockBackend({ ...OFF, available: false });
    renderWithProviders(<ScheduledExportsCard />);

    expect(await screen.findByText(/no directory for scheduled exports/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });
});
