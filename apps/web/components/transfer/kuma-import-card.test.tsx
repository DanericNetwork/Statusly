import { screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { KUMA_IMPORT_URL, KUMA_PREVIEW_URL, type KumaReport } from "@/lib/kuma-import";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { KumaImportCard } from "./kuma-import-card";
import { pickOption } from "@/test/select";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

const PREVIEW: KumaReport = {
  applied: false,
  items: [
    { kind: "channel", ref: "team-discord", name: "Team Discord", action: "create", at: "$.channels[0]" },
    { kind: "monitor", ref: "api", name: "API", action: "create", at: "$.monitors[0]" },
    { kind: "monitor", ref: "nightly-backup", name: "Nightly backup", action: "create", at: "$.monitors[1]" },
  ],
  counts: { create: 3 },
  secrets: [],
  warnings: [],
  source: { format: "sqlite", version: "2.x" },
  skipped: [{ kind: "channel", name: "Pushover phone", reason: "Statusly has no pushover channel." }],
  notes: [{ kind: "status_page", name: "Example Status", message: "Its address is /status-page: /status is taken by Statusly." }],
  push: [{ ref: "nightly-backup", name: "Nightly backup", url: "" }],
};

const DONE: KumaReport = {
  ...PREVIEW,
  applied: true,
  push: [{ ref: "nightly-backup", name: "Nightly backup", url: "https://status.example.com/api/push/TOKEN" }],
};

type Call = { method: string; url: string };

function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

describe("KumaImportCard", () => {
  let calls: Call[];
  let answer: (url: string) => Response;
  let agents: { id: number; name: string; status: string; last_seen_at: string | null }[];

  beforeEach(() => {
    resetCsrfToken();
    calls = [];
    agents = [];
    answer = (url) => json(url.startsWith(KUMA_IMPORT_URL) ? DONE : PREVIEW);
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init?: RequestInit) => {
        if (url === "/api/auth/csrf") return json({ csrf_token: "csrf" });
        if (url === "/api/agents") return json({ agents });
        calls.push({ method: init?.method ?? "GET", url });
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
    const file = new File(["SQLite format 3\0"], "kuma.db", { type: "application/octet-stream" });
    return user.upload(screen.getByLabelText("Uptime Kuma file"), file);
  }

  it("shows a guide to the file", () => {
    renderWithProviders(<KumaImportCard />);
    expect(screen.getByText(/kuma\.db is in Uptime Kuma's data folder/)).toBeInTheDocument();
    expect(screen.getByText(/MariaDB isn't supported/)).toBeInTheDocument();
  });

  it("previews, lists what is left out, and imports", async () => {
    const { user } = renderWithProviders(<KumaImportCard />);
    await pick(user);

    expect(await screen.findByText("Uptime Kuma 2.x database")).toBeInTheDocument();
    expect(calls).toEqual([{ method: "POST", url: KUMA_PREVIEW_URL }]);
    expect(screen.getByText("API")).toBeInTheDocument();
    expect(screen.getByText(/3 new · 1 not imported/)).toBeInTheDocument();
    expect(screen.getByText("Pushover phone")).toBeInTheDocument();
    expect(screen.getByText(/Statusly has no pushover channel/)).toBeInTheDocument();
    expect(screen.getByText(/taken by Statusly/)).toBeInTheDocument();
    expect(screen.getByText("Push monitors get new URLs")).toBeInTheDocument();
    expect(screen.getAllByText(/History isn't imported/).length).toBeGreaterThan(0);

    await user.click(screen.getByRole("button", { name: "Import 3 changes" }));
    expect(await screen.findByText("https://status.example.com/api/push/TOKEN")).toBeInTheDocument();
    expect(calls.at(-1)).toEqual({ method: "POST", url: KUMA_IMPORT_URL });
    expect(toastSuccess).toHaveBeenCalledWith("Imported: 3 new, 0 changed.");
  });

  it("sends the agent chosen for Docker monitors and previews again", async () => {
    agents = [{ id: 1, name: "edge", status: "online", last_seen_at: null }];
    const { user } = renderWithProviders(<KumaImportCard />);
    const select = await screen.findByLabelText("Agent for Docker monitors");
    await pick(user);
    await screen.findByText("Uptime Kuma 2.x database");

    await pickOption(user, select, "edge");
    await waitFor(() => expect(calls.at(-1)).toEqual({ method: "POST", url: `${KUMA_PREVIEW_URL}?docker_agent=edge` }));
  });

  it("explains a file that isn't Uptime Kuma's", async () => {
    answer = () => json({ error: "x", code: "not_kuma" }, 422);
    const { user } = renderWithProviders(<KumaImportCard />);
    await pick(user);
    expect(await screen.findByText("This isn't an Uptime Kuma backup or kuma.db.")).toBeInTheDocument();
  });
});
