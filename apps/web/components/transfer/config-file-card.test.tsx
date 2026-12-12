import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { CONFIG_EXPORT_URL, CONFIG_IMPORT_URL, CONFIG_PREVIEW_URL, type ConfigReport } from "@/lib/config-file";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { ConfigFileCard } from "./config-file-card";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

const PREVIEW: ConfigReport = {
  applied: false,
  items: [
    { kind: "channel", ref: "ops", name: "Ops", action: "unchanged", at: "$.channels[0]" },
    { kind: "monitor", ref: "api", name: "API", action: "create", at: "$.monitors[0]" },
    { kind: "status_page", ref: "public", name: "Public", action: "update", at: "$.status_pages[0]" },
  ],
  counts: { unchanged: 1, create: 1, update: 1 },
  secrets: [{ kind: "monitor", ref: "api", name: "API", path: "basic_auth.password", at: "$.monitors[0].config.basic_auth.password" }],
  warnings: [{ at: "$.monitors[0].agents[0]", message: 'No agent is named "ams", so the monitor leaves it out.' }],
};

type Call = { method: string; url: string; body: unknown };

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

describe("ConfigFileCard", () => {
  let calls: Call[];
  let answer: (url: string) => Response;

  beforeEach(() => {
    resetCsrfToken();
    calls = [];
    answer = () => json(PREVIEW);
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init?: RequestInit) => {
        if (url === "/api/auth/csrf") return json({ csrf_token: "csrf" });
        calls.push({ method: init?.method ?? "GET", url, body: init?.body });
        return answer(url);
      }),
    );
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    toastSuccess.mockReset();
    toastError.mockReset();
  });

  function pick(user: ReturnType<typeof renderWithProviders>["user"]) {
    const file = new File(['{"format": "statusly.config/v1"}'], "config.json", { type: "application/json" });
    return user.upload(screen.getByLabelText("Import a config file"), file).then(() => file);
  }

  it("links the export download", () => {
    renderWithProviders(<ConfigFileCard />);
    expect(screen.getByRole("link", { name: "Download config file" })).toHaveAttribute("href", CONFIG_EXPORT_URL);
  });

  it("previews a picked file, then imports it on confirmation", async () => {
    const { user } = renderWithProviders(<ConfigFileCard />);
    const file = await pick(user);

    const preview = await screen.findByRole("region", { name: "What the import does" });
    expect(calls).toEqual([{ method: "POST", url: CONFIG_PREVIEW_URL, body: file }]);
    expect(within(preview).getByText("1 new · 1 changed · 1 unchanged")).toBeInTheDocument();
    expect(within(preview).getByText("API: setting basic_auth.password")).toBeInTheDocument();
    expect(within(preview).getByText("$.monitors[0].agents[0]")).toBeInTheDocument();
    expect(within(preview).getByRole("columnheader", { name: "Monitors" })).toBeInTheDocument();

    answer = () => json({ ...PREVIEW, applied: true });
    await user.click(within(preview).getByRole("button", { name: "Import 2 changes" }));
    await waitFor(() => expect(toastSuccess).toHaveBeenCalledWith("Imported: 1 new, 1 changed, 1 unchanged."));
    expect(calls[1]).toEqual({ method: "POST", url: CONFIG_IMPORT_URL, body: file });
    expect(screen.queryByRole("region", { name: "What the import does" })).not.toBeInTheDocument();
  });

  it("lists the problems of an invalid file by JSON path", async () => {
    answer = () =>
      json(
        {
          error: "The file has problems.",
          code: "invalid_config",
          fields: { "$.monitors[0].interval_seconds": "Use an interval of at least 20 seconds." },
          warnings: [{ at: "$.monitors[0].agents[0]", message: "No agent is named \"ams\"." }],
        },
        422,
      );
    const { user } = renderWithProviders(<ConfigFileCard />);
    await pick(user);

    expect(await screen.findByText("The file has problems")).toBeInTheDocument();
    expect(screen.getByText("$.monitors[0].interval_seconds")).toBeInTheDocument();
    expect(screen.getByText(/Use an interval of at least 20 seconds/)).toBeInTheDocument();
    expect(screen.getByText("$.monitors[0].agents[0]")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Import/ })).not.toBeInTheDocument();
  });

  it("offers nothing to import when nothing changes", async () => {
    answer = () => json({ ...PREVIEW, items: [PREVIEW.items[0]], counts: { unchanged: 1 }, secrets: [], warnings: [] });
    const { user } = renderWithProviders(<ConfigFileCard />);
    await pick(user);
    expect(await screen.findByRole("button", { name: "Nothing to import" })).toBeDisabled();
  });
});
