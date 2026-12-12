import { screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { SessionContext, type Session } from "@/components/app-shell/session-context";
import type { Tab } from "@/lib/admin-settings";
import { resetCsrfToken } from "@/lib/session";
import type { SettingInfo } from "@/lib/settings";
import { renderWithProviders } from "@/test/render";

import { AdminSettings } from "./admin-settings";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

function info(key: string, over: Partial<SettingInfo> = {}): SettingInfo {
  return { key, env: key.toUpperCase(), value: "", default: "", source: "default", locked: false, secret: false, ...over };
}

const SITE: Tab = {
  name: "site",
  status: "green",
  optional: false,
  settings: [
    info("site_name", { value: "Statusly", default: "Statusly" }),
    info("public_url", { value: "https://status.acme.test", source: "db" }),
    info("noindex", { value: true, default: false, source: "env", locked: true }),
  ],
};

const CHAT: Tab = {
  name: "chat",
  status: "amber",
  optional: true,
  settings: [info("chat_url", { value: "https://chat.acme.test", source: "db" })],
  tests: ["chat"],
};

type Call = { method: string; url: string; body: unknown; headers: Record<string, string> };

function mockBackend(load: { status: number; body: unknown } = { status: 200, body: { tabs: [SITE, CHAT] } }) {
  const calls: Call[] = [];
  const fetchMock = vi.fn(async (url: string, init: RequestInit = {}): Promise<Response> => {
    const method = init.method ?? "GET";
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ method, url, body, headers: init.headers as Record<string, string> });
    const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
    if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
    if (url === "/api/admin/settings") return json(load.status, load.body);
    if (method === "PUT" && url === "/api/admin/settings/site") {
      const values = (body as { settings: Record<string, unknown> }).settings;
      if (values.public_url === "nope") {
        return json(422, { error: "Check the highlighted fields.", fields: { public_url: "must be a full http:// or https:// address" } });
      }
      return json(200, {
        ...SITE,
        settings: SITE.settings.map((s) => (s.key in values ? { ...s, value: values[s.key], source: "db" } : s)),
      });
    }
    if (url === "/api/admin/settings/test/chat") return json(200, { ok: true });
    return json(404, { error: "Not found." });
  });
  vi.stubGlobal("fetch", fetchMock);
  return { calls, fetchMock };
}

function renderPage() {
  const session: Session = {
    user: { id: "1", email: "ann@example.com", role: "admin", created_at: "2026-12-01T10:00:00Z" },
    setUser: vi.fn(),
    signOut: vi.fn(),
    siteName: "Statusly",
    setSiteName: vi.fn(),
    move: { moving: false },
    setMove: vi.fn(),
  };
  const view = renderWithProviders(
    <SessionContext value={session}>
      <AdminSettings />
    </SessionContext>,
  );
  return { ...view, session };
}

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  toastSuccess.mockClear();
  toastError.mockClear();
});

describe("AdminSettings", () => {
  it("shows one tab per wizard step, with .env settings read-only", async () => {
    mockBackend();
    renderPage();

    expect(await screen.findByRole("tab", { name: /Site/ })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tab", { name: /chat/ })).toBeInTheDocument();
    expect(screen.getByLabelText(/^Site name/)).toHaveValue("Statusly");
    expect(screen.getByRole("switch", { name: /Hide from search engines/ })).toBeDisabled();
    expect(screen.getByText("from .env")).toBeInTheDocument();
    expect(screen.getByText("saved")).toBeInTheDocument();
  });

  it("saves a tab with the CSRF token and shows the new site name at once", async () => {
    const { calls } = mockBackend();
    const { user, session } = renderPage();

    const name = await screen.findByLabelText(/^Site name/);
    await user.clear(name);
    await user.type(name, "Acme status");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(session.setSiteName).toHaveBeenCalledWith("Acme status"));
    const put = calls.find((c) => c.method === "PUT");
    expect(put?.body).toEqual({ settings: { site_name: "Acme status" } });
    expect(put?.headers["X-CSRF-Token"]).toBe("csrf");
    expect(toastSuccess).toHaveBeenCalledWith("Settings saved.");
    // The form starts over with what the backend stored.
    expect(await screen.findByLabelText(/^Site name/)).toHaveValue("Acme status");
    expect(screen.getAllByText("saved")).toHaveLength(2);
  });

  it("puts 422 field errors on their inputs", async () => {
    mockBackend();
    const { user, session } = renderPage();

    const url = await screen.findByLabelText(/^Public URL/);
    await user.clear(url);
    await user.type(url, "nope");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("must be a full http:// or https:// address")).toBeInTheDocument();
    expect(session.setSiteName).not.toHaveBeenCalled();
    expect(toastSuccess).not.toHaveBeenCalled();
  });

  it("runs an integration's test button", async () => {
    const { calls } = mockBackend();
    const { user } = renderPage();

    await user.click(await screen.findByRole("tab", { name: /chat/ }));
    await user.click(await screen.findByRole("button", { name: "Test chat" }));

    expect(await screen.findByText("It works.")).toBeInTheDocument();
    expect(calls.some((c) => c.method === "POST" && c.url === "/api/admin/settings/test/chat")).toBe(true);
  });

  it("offers a retry when the settings can't be loaded", async () => {
    const { fetchMock } = mockBackend();
    fetchMock.mockResolvedValueOnce(new Response("Bad Gateway", { status: 502 }));
    const { user } = renderPage();

    await user.click(await screen.findByRole("button", { name: "Try again" }));

    expect(await screen.findByLabelText(/^Site name/)).toBeInTheDocument();
  });
});
