import { screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetCsrfToken } from "@/lib/session";
import type { UpdateStatus } from "@/lib/updates";
import { renderWithProviders } from "@/test/render";

import { Updates } from "./updates";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

const V120 = {
  tag: "v1.2.0",
  name: "Statusly 1.2",
  notes: "## New\n\n- An updates page",
  url: "https://github.com/DanericNetwork/Statusly/releases/tag/v1.2.0",
  published_at: "2026-12-12T10:00:00Z",
  prerelease: false,
};
const V111 = { ...V120, tag: "v1.1.1", name: "v1.1.1", notes: "", url: "https://example.com/v1.1.1" };

const BEHIND: UpdateStatus = {
  current: "v1.1.0",
  current_release: true,
  check_enabled: true,
  latest: V120,
  update_available: true,
  checked_at: "2026-12-13T09:00:00Z",
  check_error: "",
  changelog: [V120, V111],
  target: "v1.2.0",
  agents: [
    { id: 1, name: "master", status: "online", builtin: true, version: "v1.1.0", outdated: true },
    { id: 2, name: "fra-1", status: "online", builtin: false, version: "v1.2.0", outdated: false },
    { id: 3, name: "new-box", status: "pending", builtin: false, version: "", outdated: false },
  ],
  outdated_agents: 1,
  repo_url: "https://github.com/DanericNetwork/Statusly",
};

type Call = { method: string; url: string };

function mockBackend(first: UpdateStatus, afterCheck: UpdateStatus = first) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}): Promise<Response> => {
      const method = init.method ?? "GET";
      calls.push({ method, url });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (method === "GET" && url === "/api/admin/updates") return json(200, first);
      if (method === "POST" && url === "/api/admin/updates/check") return json(200, afterCheck);
      return json(404, { error: "Not found." });
    }),
  );
  return calls;
}

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  toastSuccess.mockClear();
  toastError.mockClear();
});

describe("Updates", () => {
  it("shows the new release, its notes and the agents behind", async () => {
    mockBackend(BEHIND);
    renderWithProviders(<Updates />);

    expect(await screen.findByText("v1.2.0 is out")).toBeInTheDocument();
    expect(screen.getByText("Running").nextElementSibling).toHaveTextContent("v1.1.0");
    expect(screen.getByRole("heading", { name: "Statusly 1.2" })).toBeInTheDocument();
    expect(screen.getByText("An updates page")).toBeInTheDocument();
    expect(screen.getByText("This release has no notes.")).toBeInTheDocument();

    expect(screen.getByText("1 behind")).toBeInTheDocument();
    const rows = screen.getAllByRole("row");
    expect(within(rows[1]).getByText("Update")).toBeInTheDocument();
    expect(within(rows[2]).getByText("Up to date")).toBeInTheDocument();
    expect(within(rows[3]).getByText("Not enrolled")).toBeInTheDocument();
  });

  it("gives the update commands", async () => {
    mockBackend(BEHIND);
    const { user } = renderWithProviders(<Updates />);

    expect(await screen.findByText(/git pull && docker compose pull && docker compose up -d/)).toBeInTheDocument();
    await user.click(screen.getByRole("tab", { name: "Agent (Linux)" }));
    expect(screen.getByText(/releases\/latest\/download\/install-agent\.sh \| sh$/)).toBeInTheDocument();
    expect(screen.getByText("| sh -s -- --version v1.2.0")).toBeInTheDocument();
  });

  it("checks again on demand", async () => {
    const calls = mockBackend(BEHIND, { ...BEHIND, current: "v1.2.0", update_available: false, changelog: [] });
    const { user } = renderWithProviders(<Updates />);

    await user.click(await screen.findByRole("button", { name: "Check now" }));
    expect(await screen.findByText("This server runs the latest release.")).toBeInTheDocument();
    expect(calls).toContainEqual({ method: "POST", url: "/api/admin/updates/check" });
    expect(screen.queryByText("What's new")).not.toBeInTheDocument();
  });

  it("says so when the check is off", async () => {
    mockBackend({ ...BEHIND, check_enabled: false, latest: null, update_available: false, changelog: [], checked_at: null, target: "v1.1.0" });
    renderWithProviders(<Updates />);

    expect(await screen.findByText(/The update check is off/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Check now" })).not.toBeInTheDocument();
  });
});
