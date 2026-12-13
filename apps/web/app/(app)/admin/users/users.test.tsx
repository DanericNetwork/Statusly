import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { SessionContext, type Session } from "@/components/app-shell/session-context";
import type { AdminUser } from "@/lib/admin-users";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { Users } from "./users";
import { pickOption } from "@/test/select";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

const ROOT: AdminUser = { id: "1", email: "root@example.com", role: "admin", created_at: "2026-12-01T10:00:00Z", disabled_at: null };
const ADA: AdminUser = { id: "2", email: "ada@example.com", role: "member", created_at: "2026-12-02T10:00:00Z", disabled_at: null };
const BOB: AdminUser = {
  id: "3",
  email: "bob@example.com",
  role: "member",
  created_at: "2026-12-03T10:00:00Z",
  disabled_at: "2026-12-04T10:00:00Z",
};

type Call = { method: string; url: string; body: unknown; headers: Record<string, string> };

function mockBackend(load: { status: number; body: unknown } = { status: 200, body: { users: [ROOT, ADA, BOB] } }) {
  const calls: Call[] = [];
  const fetchMock = vi.fn(async (url: string, init: RequestInit = {}): Promise<Response> => {
    const method = init.method ?? "GET";
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ method, url, body, headers: init.headers as Record<string, string> });
    const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
    if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
    if (method === "GET" && url === "/api/admin/users") return json(load.status, load.body);
    if (method === "POST" && url === "/api/admin/users") {
      const { email, role } = body as { email: string; role: string };
      if (email === "ada@example.com") {
        return json(409, { error: "An account with this email already exists.", code: "email_taken" });
      }
      return json(201, {
        user: { id: "4", email, role, created_at: "2026-12-05T10:00:00Z", disabled_at: null },
        temporary_password: "abcd-efgh-jkmn-pqrs",
      });
    }
    if (method === "PATCH" && url === "/api/admin/users/2") {
      const patch = body as { role?: string; disabled?: boolean };
      return json(200, {
        user: {
          ...ADA,
          ...(patch.role ? { role: patch.role } : {}),
          ...(patch.disabled ? { disabled_at: "2026-12-05T10:00:00Z" } : {}),
        },
      });
    }
    if (method === "POST" && url === "/api/admin/users/2/password") {
      return json(200, { user: ADA, temporary_password: "wxyz-2345-6789-abcd" });
    }
    return json(404, { error: "Not found." });
  });
  vi.stubGlobal("fetch", fetchMock);
  return { calls, fetchMock };
}

function renderPage() {
  const session: Session = {
    user: { id: ROOT.id, email: ROOT.email, role: "admin", created_at: ROOT.created_at },
    setUser: vi.fn(),
    signOut: vi.fn(),
    siteName: "Statusly",
    setSiteName: vi.fn(),
    move: { moving: false },
    setMove: vi.fn(),
  };
  return renderWithProviders(
    <SessionContext value={session}>
      <Users />
    </SessionContext>,
  );
}

function row(email: string) {
  return screen.getByRole("row", { name: new RegExp(email) });
}

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  toastSuccess.mockClear();
  toastError.mockClear();
});

describe("Users", () => {
  it("lists every account, without actions on the admin's own row", async () => {
    mockBackend();
    renderPage();

    await screen.findByText("ada@example.com");
    expect(within(row("root@example.com")).getByText("You")).toBeInTheDocument();
    expect(within(row("root@example.com")).queryByRole("button")).not.toBeInTheDocument();
    expect(within(row("bob@example.com")).getByText("Disabled")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Actions for ada@example.com" })).toBeInTheDocument();
  });

  it("creates a user and shows the temporary password once", async () => {
    const { calls } = mockBackend();
    const { user } = renderPage();

    await user.click(await screen.findByRole("button", { name: "Add user" }));
    const dialog = await screen.findByRole("dialog", { name: "Add user" });
    await user.type(within(dialog).getByLabelText("Email"), "grace@example.com");
    await pickOption(user, within(dialog).getByLabelText("Role"), "Admin");
    await user.click(within(dialog).getByRole("button", { name: "Add user" }));

    const shown = await screen.findByRole("dialog", { name: "Temporary password" });
    expect(within(shown).getByLabelText("Temporary password")).toHaveValue("abcd-efgh-jkmn-pqrs");
    const post = calls.find((c) => c.method === "POST" && c.url === "/api/admin/users");
    expect(post?.body).toEqual({ email: "grace@example.com", role: "admin" });
    expect(post?.headers["X-CSRF-Token"]).toBe("csrf");

    await user.click(within(shown).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(within(row("grace@example.com")).getByText("Admin")).toBeInTheDocument();
  });

  it("shows a taken email on the email field", async () => {
    mockBackend();
    const { user } = renderPage();

    await user.click(await screen.findByRole("button", { name: "Add user" }));
    const dialog = await screen.findByRole("dialog", { name: "Add user" });
    await user.type(within(dialog).getByLabelText("Email"), "ada@example.com");
    await user.click(within(dialog).getByRole("button", { name: "Add user" }));

    expect(await within(dialog).findByText("An account with this email address already exists.")).toBeInTheDocument();
    expect(screen.queryByRole("dialog", { name: "Temporary password" })).not.toBeInTheDocument();
  });

  it("changes a role at once and asks before disabling", async () => {
    const { calls } = mockBackend();
    const { user } = renderPage();

    await user.click(await screen.findByRole("button", { name: "Actions for ada@example.com" }));
    await user.click(await screen.findByRole("menuitem", { name: "Make admin" }));
    await waitFor(() => expect(toastSuccess).toHaveBeenCalledWith("ada@example.com is now an admin."));
    expect(calls.find((c) => c.method === "PATCH")?.body).toEqual({ role: "admin" });

    await user.click(screen.getByRole("button", { name: "Actions for ada@example.com" }));
    await user.click(await screen.findByRole("menuitem", { name: "Disable" }));
    const confirm = await screen.findByRole("alertdialog", { name: "Disable ada@example.com?" });
    expect(calls.filter((c) => c.method === "PATCH")).toHaveLength(1);
    await user.click(within(confirm).getByRole("button", { name: "Disable" }));

    await waitFor(() => expect(toastSuccess).toHaveBeenCalledWith("ada@example.com is disabled and signed out everywhere."));
    expect(calls.filter((c) => c.method === "PATCH").at(-1)?.body).toEqual({ disabled: true });
    expect(within(row("ada@example.com")).getByText("Disabled")).toBeInTheDocument();
  });

  it("sets a temporary password after asking", async () => {
    const { calls } = mockBackend();
    const { user } = renderPage();

    await user.click(await screen.findByRole("button", { name: "Actions for ada@example.com" }));
    await user.click(await screen.findByRole("menuitem", { name: "Set temporary password" }));
    const confirm = await screen.findByRole("alertdialog", { name: "Set a temporary password for ada@example.com?" });
    await user.click(within(confirm).getByRole("button", { name: "Set temporary password" }));

    const shown = await screen.findByRole("dialog", { name: "Temporary password" });
    expect(within(shown).getByLabelText("Temporary password")).toHaveValue("wxyz-2345-6789-abcd");
    expect(calls.some((c) => c.method === "POST" && c.url === "/api/admin/users/2/password")).toBe(true);
  });

  it("offers a retry when the users can't be loaded", async () => {
    const { fetchMock } = mockBackend();
    fetchMock.mockResolvedValueOnce(new Response("Bad Gateway", { status: 502 }));
    const { user } = renderPage();

    await user.click(await screen.findByRole("button", { name: "Try again" }));

    expect(await screen.findByText("ada@example.com")).toBeInTheDocument();
  });
});
