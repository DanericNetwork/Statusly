import { screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { ResetPassword } from "./reset-password";

const router = { replace: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));
const toastSuccess = vi.fn();
vi.mock("sonner", () => ({ toast: { success: (...args: unknown[]) => toastSuccess(...args), error: vi.fn() } }));

type Answer = { status: number; body: unknown };

// Answers /api/auth/options and /api/auth/csrf itself, and other URLs from
// answers.
function mockBackend(answers: Record<string, Answer>, emailLinks = true) {
  const fetchMock = vi.fn(async (url: string) => {
    const answer: Answer =
      url === "/api/auth/options"
        ? { status: 200, body: { email_links: emailLinks, signup_open: false, site_name: "Statusly" } }
        : url === "/api/auth/csrf"
          ? { status: 200, body: { csrf_token: "csrf" } }
          : (answers[url] ?? { status: 500, body: {} });
    return new Response(JSON.stringify(answer.body), { status: answer.status });
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

function posted(fetchMock: ReturnType<typeof mockBackend>, url: string): unknown {
  const call = fetchMock.mock.calls.find(([u]) => u === url) as unknown as [string, RequestInit] | undefined;
  return call && JSON.parse(call[1].body as string);
}

const USER = { id: "1", email: "ann@example.com", role: "member", created_at: "2026-12-01T10:00:00Z" };
const TOKEN = "I-Zvc-58Y-V8QoEYqEEIxVVoIAedrJ-v1UGzkmGhOCE";

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  router.replace.mockClear();
  toastSuccess.mockClear();
  window.history.replaceState(null, "", "/");
});

describe("ResetPassword", () => {
  it("sends the token only with the new password, then opens the app", async () => {
    window.history.replaceState(null, "", `/reset-password#token=${TOKEN}`);
    const fetchMock = mockBackend({
      "/api/auth/password-reset/use": { status: 200, body: { user: USER, csrf_token: "next" } },
    });
    const { user } = renderWithProviders(<ResetPassword />);

    await user.type(await screen.findByLabelText("New password"), "a brand new passphrase");
    await user.type(screen.getByLabelText("New password again"), "a different passphrase");
    await user.click(screen.getByRole("button", { name: "Set password" }));
    expect(await screen.findByText("The passwords don't match.")).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();

    await user.clear(screen.getByLabelText("New password again"));
    await user.type(screen.getByLabelText("New password again"), "a brand new passphrase");
    await user.click(screen.getByRole("button", { name: "Set password" }));

    await waitFor(() => expect(router.replace).toHaveBeenCalledWith("/"));
    expect(toastSuccess).toHaveBeenCalledWith("Password changed. You're signed in.");
    expect(posted(fetchMock, "/api/auth/password-reset/use")).toEqual({ token: TOKEN, password: "a brand new passphrase" });
  });

  it("offers a new link when the link no longer works", async () => {
    window.history.replaceState(null, "", `/reset-password#token=${TOKEN}`);
    mockBackend({
      "/api/auth/password-reset/use": { status: 400, body: { error: "expired", code: "link_invalid" } },
    });
    const { user } = renderWithProviders(<ResetPassword />);

    await user.type(await screen.findByLabelText("New password"), "a brand new passphrase");
    await user.type(screen.getByLabelText("New password again"), "a brand new passphrase");
    await user.click(screen.getByRole("button", { name: "Set password" }));

    expect(
      await screen.findByText("This link has expired or was already used. Ask for a new one below."),
    ).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Send reset link" })).toBeInTheDocument();
  });

  it("asks for a reset link without a token", async () => {
    const fetchMock = mockBackend({ "/api/auth/password-reset": { status: 202, body: {} } });
    const { user } = renderWithProviders(<ResetPassword />);

    await user.type(await screen.findByLabelText("Email"), "ann@example.com");
    await user.click(screen.getByRole("button", { name: "Send reset link" }));

    expect(await screen.findByText(/If ann@example.com has an account here/)).toBeInTheDocument();
    expect(posted(fetchMock, "/api/auth/password-reset")).toEqual({ email: "ann@example.com" });
  });
});
