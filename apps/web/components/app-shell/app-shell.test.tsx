import { act, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { AppShell } from "./app-shell";

vi.mock("next/navigation", () => ({ usePathname: () => "/", useRouter: () => ({ refresh: vi.fn() }) }));

const ADMIN = { id: "1", email: "ann@example.com", role: "admin", created_at: "2026-12-01T10:00:00Z" };
const MEMBER = { ...ADMIN, id: "2", email: "bob@example.com", role: "member" };

type Answer = { status: number; body: unknown };

// A backend whose /api/auth/me answers with the current `me`.
function mockBackend(initial: typeof ADMIN | null) {
  const backend = { me: initial, siteName: "Statusly" };
  const fetchMock = vi.fn(async (url: string): Promise<Response> => {
    const answers: Record<string, Answer> = {
      "/api/auth/me": backend.me
        ? { status: 200, body: { user: backend.me } }
        : { status: 401, body: { error: "You are not signed in.", code: "unauthenticated" } },
      "/api/auth/options": { status: 200, body: { email_links: false, signup_open: false, site_name: backend.siteName } },
      "/api/auth/csrf": { status: 200, body: { csrf_token: "t" } },
      "/api/auth/logout": { status: 200, body: { csrf_token: "t2" } },
    };
    const answer = answers[url] ?? { status: 404, body: {} };
    return new Response(JSON.stringify(answer.body), { status: answer.status });
  });
  vi.stubGlobal("fetch", fetchMock);
  return { backend, fetchMock };
}

function setVisibility(state: DocumentVisibilityState) {
  Object.defineProperty(document, "visibilityState", { configurable: true, get: () => state });
  document.dispatchEvent(new Event("visibilitychange"));
}

beforeEach(() => resetCsrfToken());
afterEach(() => vi.unstubAllGlobals());

describe("AppShell", () => {
  it("shows the sign-in form instead of the page while signed out", async () => {
    mockBackend(null);
    renderWithProviders(<AppShell>page</AppShell>);

    expect(await screen.findByRole("button", { name: "Sign in" })).toBeInTheDocument();
    expect(screen.queryByText("page")).not.toBeInTheDocument();
  });

  it("shows admin entries to admins", async () => {
    mockBackend(ADMIN);
    renderWithProviders(<AppShell>page</AppShell>);

    expect(await screen.findByText("page")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Monitors" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Settings" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Users" })).toBeInTheDocument();
  });

  it("hides admin entries from members", async () => {
    mockBackend(MEMBER);
    renderWithProviders(<AppShell>page</AppShell>);

    expect(await screen.findByRole("link", { name: "Monitors" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Settings" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Users" })).not.toBeInTheDocument();
  });

  it("shows the site's name in the sidebar and follows changes", async () => {
    const { backend } = mockBackend(MEMBER);
    backend.siteName = "Acme status";
    renderWithProviders(<AppShell>page</AppShell>);
    expect(await screen.findByText("Acme status")).toBeInTheDocument();

    backend.siteName = "Acme uptime";
    act(() => setVisibility("visible"));

    expect(await screen.findByText("Acme uptime")).toBeInTheDocument();
  });

  it("signs out from the user menu", async () => {
    const { fetchMock } = mockBackend(MEMBER);
    const { user } = renderWithProviders(<AppShell>page</AppShell>);

    await user.click(await screen.findByRole("button", { name: "Your account" }));
    await user.click(await screen.findByRole("menuitem", { name: "Sign out" }));

    expect(await screen.findByRole("button", { name: "Sign in" })).toBeInTheDocument();
    expect(fetchMock.mock.calls.map(([url]) => url)).toContain("/api/auth/logout");
  });

  it("shows the sign-in form when the session ended elsewhere", async () => {
    const { backend } = mockBackend(MEMBER);
    renderWithProviders(<AppShell>page</AppShell>);
    expect(await screen.findByText("page")).toBeInTheDocument();

    // The password was changed in another browser.
    backend.me = null;
    act(() => setVisibility("visible"));

    await waitFor(() => expect(screen.queryByText("page")).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: "Sign in" })).toBeInTheDocument();
  });

  it("offers a retry when the backend can't be reached", async () => {
    const { fetchMock } = mockBackend(MEMBER);
    fetchMock.mockResolvedValueOnce(new Response("Bad Gateway", { status: 502 }));
    const { user } = renderWithProviders(<AppShell>page</AppShell>);

    await user.click(await screen.findByRole("button", { name: "Try again" }));

    expect(await screen.findByText("page")).toBeInTheDocument();
  });
});
