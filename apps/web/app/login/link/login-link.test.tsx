import { screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { LoginLink } from "./login-link";

const router = { replace: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));
const toastError = vi.fn();
vi.mock("sonner", () => ({ toast: { error: (...args: unknown[]) => toastError(...args) } }));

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
  toastError.mockClear();
  window.history.replaceState(null, "", "/");
});

describe("LoginLink", () => {
  it("posts the token only on a click, then opens the app", async () => {
    window.history.replaceState(null, "", `/login/link#token=${TOKEN}`);
    const fetchMock = mockBackend({ "/api/auth/login-link/use": { status: 200, body: { user: USER, csrf_token: "next" } } });
    const { user } = renderWithProviders(<LoginLink />);

    const button = await screen.findByRole("button", { name: "Sign in" });
    expect(fetchMock).not.toHaveBeenCalled();

    await user.click(button);
    await waitFor(() => expect(router.replace).toHaveBeenCalledWith("/"));
    expect(posted(fetchMock, "/api/auth/login-link/use")).toEqual({ token: TOKEN });
  });

  it("offers a new link when the link no longer works", async () => {
    window.history.replaceState(null, "", `/login/link#token=${TOKEN}`);
    mockBackend({
      "/api/auth/login-link/use": { status: 400, body: { error: "expired", code: "link_invalid" } },
    });
    const { user } = renderWithProviders(<LoginLink />);

    await user.click(await screen.findByRole("button", { name: "Sign in" }));

    expect(
      await screen.findByText("This link has expired or was already used. Ask for a new one below."),
    ).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Send sign-in link" })).toBeInTheDocument();
    expect(router.replace).not.toHaveBeenCalled();
  });

  it("asks for a link without a token and says it is on its way", async () => {
    const fetchMock = mockBackend({ "/api/auth/login-link": { status: 202, body: {} } });
    const { user } = renderWithProviders(<LoginLink />);

    await user.type(await screen.findByLabelText("Email"), "ann@example.com");
    await user.click(screen.getByRole("button", { name: "Send sign-in link" }));

    expect(await screen.findByText("Check your mail")).toBeInTheDocument();
    expect(posted(fetchMock, "/api/auth/login-link")).toEqual({ email: "ann@example.com" });
  });

  it("says when email is not set up", async () => {
    mockBackend({}, false);
    renderWithProviders(<LoginLink />);
    expect(await screen.findByText(/Email is not set up on this Statusly/)).toBeInTheDocument();
    expect(screen.queryByLabelText("Email")).not.toBeInTheDocument();
  });
});
