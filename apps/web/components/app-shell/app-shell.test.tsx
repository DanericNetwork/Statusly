import { act, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { MOVING_EVENT, resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { AppShell } from "./app-shell";

vi.mock("next/navigation", () => ({ usePathname: () => "/", useRouter: () => ({ refresh: vi.fn() }) }));

const ADMIN = { id: "1", email: "ann@example.com", role: "admin", created_at: "2026-12-01T10:00:00Z" };
const MEMBER = { ...ADMIN, id: "2", email: "bob@example.com", role: "member" };

type Answer = { status: number; body: unknown };

// A backend whose /api/auth/me answers with the current `me`.
function mockBackend(initial: typeof ADMIN | null) {
  const backend = { me: initial, siteName: "Statusly", moving: false, movedTo: "", sameUrl: false, updates: null as unknown };
  const fetchMock = vi.fn(async (url: string): Promise<Response> => {
    const answers: Record<string, Answer> = {
      "/api/auth/me": backend.me
        ? { status: 200, body: { user: backend.me } }
        : { status: 401, body: { error: "You are not signed in.", code: "unauthenticated" } },
      "/api/auth/options": { status: 200, body: { email_links: false, signup_open: false, site_name: backend.siteName } },
      "/api/auth/csrf": { status: 200, body: { csrf_token: "t" } },
      "/api/move": {
        status: 200,
        body: backend.moving
          ? {
              moving: true,
              since: "2026-12-12T10:00:00Z",
              ...(backend.movedTo ? { moved_to: backend.movedTo } : {}),
              ...(backend.sameUrl ? { same_url: true } : {}),
            }
          : { moving: false },
      },
      "/api/auth/logout": { status: 200, body: { csrf_token: "t2" } },
      ...(backend.updates ? { "/api/admin/updates": { status: 200, body: backend.updates } } : {}),
    };
    const answer = answers[url] ?? { status: 404, body: {} };
    return new Response(JSON.stringify(answer.body), { status: answer.status });
  });
  vi.stubGlobal("fetch", fetchMock);
  return { backend, fetchMock };
}

function updates(over: Record<string, unknown>) {
  return {
    current: "v0.1.0",
    current_release: true,
    check_enabled: true,
    latest: { tag: "v0.2.0", name: "v0.2.0", notes: "", url: "", published_at: "", prerelease: false },
    update_available: false,
    checked_at: null,
    check_error: "",
    changelog: [],
    target: "v0.2.0",
    agents: [],
    outdated_agents: 0,
    repo_url: "",
    ...over,
  };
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

  it("shows admins an update notice while the master is behind", async () => {
    const { backend } = mockBackend(ADMIN);
    backend.updates = updates({ update_available: true });
    renderWithProviders(<AppShell>page</AppShell>);

    const notice = await screen.findByRole("link", { name: /Update available/ });
    expect(notice).toHaveAttribute("href", "/admin/updates");
    expect(notice).toHaveTextContent("v0.1.0 → v0.2.0");
  });

  it("shows no update notice for agents behind only", async () => {
    const { backend, fetchMock } = mockBackend(ADMIN);
    backend.updates = updates({ update_available: false, outdated_agents: 2 });
    renderWithProviders(<AppShell>page</AppShell>);

    expect(await screen.findByLabelText("Needs attention")).toBeInTheDocument();
    expect(fetchMock.mock.calls.map(([url]) => url)).toContain("/api/admin/updates");
    expect(screen.queryByRole("link", { name: /Update available/ })).not.toBeInTheDocument();
  });

  it("never asks members about updates", async () => {
    const { backend, fetchMock } = mockBackend(MEMBER);
    backend.updates = updates({ update_available: true });
    renderWithProviders(<AppShell>page</AppShell>);

    expect(await screen.findByText("page")).toBeInTheDocument();
    expect(fetchMock.mock.calls.map(([url]) => url)).not.toContain("/api/admin/updates");
    expect(screen.queryByRole("link", { name: /Update available/ })).not.toBeInTheDocument();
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

  it("shows a banner and makes forms read-only while the server moves", async () => {
    const { backend } = mockBackend(ADMIN);
    backend.moving = true;
    renderWithProviders(
      <AppShell>
        <form aria-label="edit">
          <input aria-label="name" />
        </form>
        <form aria-label="export" data-move-allowed="">
          <input aria-label="passphrase" />
        </form>
      </AppShell>,
    );

    expect(await screen.findByText("This server is moving.")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to Transfer" })).toHaveAttribute("href", "/admin/transfer");
    await waitFor(() => expect(screen.getByLabelText("edit", { selector: "form" })).toHaveAttribute("inert"));
    expect(screen.getByLabelText("export", { selector: "form" })).not.toHaveAttribute("inert");
  });

  it("says where the server moved once a transfer finished", async () => {
    const { backend } = mockBackend(MEMBER);
    backend.moving = true;
    backend.movedTo = "https://new.example.com";
    renderWithProviders(<AppShell>page</AppShell>);

    expect(await screen.findByRole("link", { name: "https://new.example.com" })).toHaveAttribute("href", "https://new.example.com");
    expect(screen.getByText(/Use the new server from now on/)).toBeInTheDocument();
    expect(screen.queryByText("This server is moving.")).not.toBeInTheDocument();
  });

  it("says to switch the DNS, not where it moved, when the domain stays", async () => {
    const { backend } = mockBackend(MEMBER);
    backend.moving = true;
    backend.movedTo = "https://status.example.com";
    backend.sameUrl = true;
    renderWithProviders(<AppShell>page</AppShell>);

    expect(await screen.findByText(/Switch the DNS to it/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "https://status.example.com" })).not.toBeInTheDocument();
    expect(screen.queryByText(/Use the new server from now on/)).not.toBeInTheDocument();
  });

  it("notices a move when a write is refused with code moving", async () => {
    const { backend } = mockBackend(MEMBER);
    renderWithProviders(<AppShell>page</AppShell>);
    expect(await screen.findByText("page")).toBeInTheDocument();
    expect(screen.queryByText("This server is moving.")).not.toBeInTheDocument();

    backend.moving = true;
    act(() => {
      window.dispatchEvent(new Event(MOVING_EVENT));
    });

    expect(await screen.findByText("This server is moving.")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Go to Transfer" })).not.toBeInTheDocument();
  });
});
