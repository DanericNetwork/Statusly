import { screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { storeToken, storedToken, type Overview } from "@/lib/setup";
import { renderWithProviders } from "@/test/render";

import { SetupWizard } from "./setup-wizard";

const replace = vi.fn();
const router = { replace, refresh: vi.fn(), push: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));
vi.mock("sonner", () => ({ toast: { error: vi.fn() } }));

type Answer = { status: number; body: unknown; headers?: Record<string, string> };
type Call = [string, RequestInit];

const SITE_SETTINGS = [
  { key: "site_name", env: "SITE_NAME", value: "Statusly", default: "Statusly", source: "default", locked: false, secret: false },
  { key: "public_url", env: "PUBLIC_URL", value: "", default: "", source: "default", locked: false, secret: false },
];

function overview(current: string, over: Partial<Record<string, Overview["steps"][number]["status"]>> = {}): Overview {
  return {
    current_step: current,
    steps: [
      { name: "token", status: "green", optional: false, skipped: false, checks: { version: "1.0.0", database: true, migrations: true } },
      { name: "admin", status: over.admin ?? "green", optional: false, skipped: false },
      { name: "site", status: over.site ?? "red", optional: false, skipped: false, settings: SITE_SETTINGS as Overview["steps"][number]["settings"] },
      { name: "review", status: "red", optional: false, skipped: false },
    ],
  };
}

// Answers by "METHOD url"; the overview answer may depend on the token.
function mockBackend(answers: Record<string, Answer | ((init: RequestInit) => Answer)>) {
  const fetchMock = vi.fn(async (url: string, init: RequestInit = {}) => {
    const entry = answers[`${init.method ?? "GET"} ${url}`];
    const answer = typeof entry === "function" ? entry(init) : (entry ?? { status: 404, body: {} });
    return new Response(JSON.stringify(answer.body), { status: answer.status, headers: answer.headers });
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

const tokenOf = (init: RequestInit) => (init.headers as Record<string, string>)["X-Setup-Token"];

beforeEach(() => sessionStorage.clear());
afterEach(() => {
  vi.unstubAllGlobals();
  replace.mockClear();
});

describe("SetupWizard", () => {
  it("asks for the token and tells a wrong one", async () => {
    mockBackend({
      "GET /api/setup/status": { status: 200, body: { completed: false, token_from_env: false } },
      "GET /api/setup": (init) =>
        tokenOf(init) === "right-token"
          ? { status: 200, body: overview("admin", { admin: "red" }) }
          : { status: 401, body: { error: "wrong", code: "setup_token_invalid" } },
    });
    const { user } = renderWithProviders(<SetupWizard />);

    expect(await screen.findByText(/docker compose logs backend \| grep setup_token/)).toBeInTheDocument();
    await user.type(screen.getByLabelText("Setup token"), "wrong-token");
    await user.click(screen.getByRole("button", { name: "Check token" }));
    expect(await screen.findByText("This token is not right.")).toBeInTheDocument();
    expect(storedToken()).toBeNull();

    await user.clear(screen.getByLabelText("Setup token"));
    await user.type(screen.getByLabelText("Setup token"), "right-token");
    await user.click(screen.getByRole("button", { name: "Check token" }));

    expect(await screen.findByText("Database reachable")).toBeInTheDocument();
    expect(storedToken()).toBe("right-token");
    await user.click(screen.getByRole("button", { name: "Continue" }));
    expect(screen.getByLabelText("Password again")).toBeInTheDocument();
  });

  it("resumes at the current step with the stored token", async () => {
    storeToken("right-token");
    const fetchMock = mockBackend({
      "GET /api/setup/status": { status: 200, body: { completed: false, token_from_env: true } },
      "GET /api/setup": { status: 200, body: overview("site") },
    });
    renderWithProviders(<SetupWizard />);

    expect(await screen.findByLabelText("Public URL")).toHaveValue(window.location.origin);
    expect(screen.getByRole("button", { name: /3\. Site/ })).toHaveAttribute("aria-current", "step");
    const call = fetchMock.mock.calls.find(([url]) => url === "/api/setup") as unknown as Call;
    expect(tokenOf(call[1])).toBe("right-token");
  });

  it("asks again when the stored token stopped working", async () => {
    storeToken("old-token");
    mockBackend({
      "GET /api/setup/status": { status: 200, body: { completed: false, token_from_env: false } },
      "GET /api/setup": { status: 401, body: { error: "wrong", code: "setup_token_invalid" } },
    });
    renderWithProviders(<SetupWizard />);

    expect(await screen.findByText("The setup token stopped working. Enter it again.")).toBeInTheDocument();
    expect(storedToken()).toBeNull();
  });

  it("says when too many wrong tokens locked the wizard", async () => {
    mockBackend({
      "GET /api/setup/status": { status: 200, body: { completed: false, token_from_env: false } },
      "GET /api/setup": { status: 429, body: { code: "too_many_attempts" }, headers: { "Retry-After": "600" } },
    });
    const { user } = renderWithProviders(<SetupWizard />);

    await user.type(await screen.findByLabelText("Setup token"), "x");
    await user.click(screen.getByRole("button", { name: "Check token" }));

    expect(await screen.findByText("Too many wrong tokens. Try again in 10 minutes.")).toBeInTheDocument();
  });

  it("saves a step and moves to the next one", async () => {
    storeToken("right-token");
    let saved = false;
    const fetchMock = mockBackend({
      "GET /api/setup/status": { status: 200, body: { completed: false, token_from_env: false } },
      "GET /api/setup": () => ({ status: 200, body: saved ? overview("review", { site: "green" }) : overview("site") }),
      "PUT /api/setup/steps/site": () => {
        saved = true;
        return { status: 200, body: {} };
      },
    });
    const { user } = renderWithProviders(<SetupWizard />);

    await user.click(await screen.findByRole("button", { name: "Save and continue" }));

    expect(await screen.findByRole("button", { name: "Finish setup" })).toBeEnabled();
    const put = fetchMock.mock.calls.find(([url]) => url === "/api/setup/steps/site") as unknown as Call;
    expect(JSON.parse(put[1].body as string)).toEqual({ settings: { public_url: window.location.origin } });
  });

  it("finishes setup and goes to the dashboard", async () => {
    storeToken("right-token");
    mockBackend({
      "GET /api/setup/status": { status: 200, body: { completed: false, token_from_env: false } },
      "GET /api/setup": { status: 200, body: { ...overview("review", { site: "green" }) } },
      "POST /api/setup/finish": { status: 200, body: { completed: true } },
    });
    const { user } = renderWithProviders(<SetupWizard />);

    await user.click(await screen.findByRole("button", { name: "Finish setup" }));

    await waitFor(() => expect(replace).toHaveBeenCalledWith("/"));
    expect(storedToken()).toBeNull();
  });

  it("offers a restore from an export next to the normal setup", async () => {
    storeToken("right-token");
    mockBackend({
      "GET /api/setup/status": { status: 200, body: { completed: false, token_from_env: false } },
      "GET /api/setup": { status: 200, body: overview("token", { admin: "red" }) },
      "GET /api/setup/import/status": { status: 200, body: { state: "none" } },
    });
    const { user } = renderWithProviders(<SetupWizard />);

    await user.click(await screen.findByRole("button", { name: "Restore from an export" }));
    expect(await screen.findByLabelText("Export file")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Back to setup" }));
    expect(await screen.findByText("Database reachable")).toBeInTheDocument();
  });

  it("leaves when setup is already finished", async () => {
    mockBackend({ "GET /api/setup/status": { status: 200, body: { completed: true, token_from_env: false } } });
    renderWithProviders(<SetupWizard />);

    await waitFor(() => expect(replace).toHaveBeenCalledWith("/"));
  });
});
