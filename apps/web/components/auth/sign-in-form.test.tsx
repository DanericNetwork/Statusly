import { screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { SignInForm } from "./sign-in-form";

const toastError = vi.fn();
vi.mock("sonner", () => ({ toast: { error: (...args: unknown[]) => toastError(...args) } }));

type Answer = { status: number; body: unknown; headers?: Record<string, string> };

// Answers /api/auth/options and /api/auth/csrf itself, and the login with
// the given answer.
function mockBackend(login: Answer, signupOpen = false, emailLinks = false) {
  const fetchMock = vi.fn(async (url: string) => {
    const answer: Answer =
      url === "/api/auth/options"
        ? { status: 200, body: { email_links: emailLinks, signup_open: signupOpen } }
        : url === "/api/auth/csrf"
          ? { status: 200, body: { csrf_token: "token" } }
          : login;
    return new Response(JSON.stringify(answer.body), { status: answer.status, headers: answer.headers });
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

const USER = { id: "1", email: "ann@example.com", role: "member", created_at: "2026-12-01T10:00:00Z" };

async function fillIn(user: ReturnType<typeof renderWithProviders>["user"], email: string, password: string) {
  if (email) await user.type(screen.getByLabelText("Email"), email);
  if (password) await user.type(screen.getByLabelText("Password"), password);
  await user.click(screen.getByRole("button", { name: "Sign in" }));
}

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  toastError.mockClear();
});

describe("SignInForm", () => {
  it("signs in and hands over the user", async () => {
    const fetchMock = mockBackend({ status: 200, body: { user: USER, csrf_token: "next" } });
    const onSignedIn = vi.fn();
    const { user } = renderWithProviders(<SignInForm onSignedIn={onSignedIn} />);

    await fillIn(user, " Ann@example.com ", "correct horse");

    await waitFor(() => expect(onSignedIn).toHaveBeenCalledWith(USER));
    const login = fetchMock.mock.calls.find(([url]) => url === "/api/auth/login") as unknown as [string, RequestInit];
    expect(JSON.parse(login[1].body as string)).toEqual({ email: "Ann@example.com", password: "correct horse" });
    expect((login[1].headers as Record<string, string>)["X-CSRF-Token"]).toBe("token");
  });

  it("checks the fields before sending", async () => {
    const fetchMock = mockBackend({ status: 500, body: {} });
    const { user } = renderWithProviders(<SignInForm onSignedIn={vi.fn()} />);

    await fillIn(user, "not-an-email", "");

    expect(await screen.findByText("Enter a valid email address.")).toBeInTheDocument();
    expect(screen.getByText("Enter your password.")).toBeInTheDocument();
    expect(screen.getByLabelText("Email")).toHaveAttribute("aria-invalid", "true");
    expect(fetchMock.mock.calls.map(([url]) => url)).not.toContain("/api/auth/login");
  });

  it("shows the backend's field errors on the matching field", async () => {
    mockBackend({
      status: 422,
      body: { error: "Check the highlighted fields.", fields: { email: "This email address is too long." } },
    });
    const { user } = renderWithProviders(<SignInForm onSignedIn={vi.fn()} />);

    await fillIn(user, "ann@example.com", "correct horse");

    expect(await screen.findByText("This email address is too long.")).toBeInTheDocument();
    expect(screen.getByLabelText("Email")).toHaveAttribute("aria-invalid", "true");
    expect(screen.getByLabelText("Password")).not.toHaveAttribute("aria-invalid");
  });

  it("says when the email or password is wrong and clears the password", async () => {
    mockBackend({ status: 401, body: { error: "Wrong email or password.", code: "invalid_credentials" } });
    const { user } = renderWithProviders(<SignInForm onSignedIn={vi.fn()} />);

    await fillIn(user, "ann@example.com", "wrong password");

    expect(await screen.findByText("Wrong email or password.")).toBeInTheDocument();
    expect(screen.getByLabelText("Password")).toHaveValue("");
  });

  it("says how long to wait after a 429", async () => {
    mockBackend({
      status: 429,
      body: { error: "Too many sign-in attempts.", code: "too_many_attempts" },
      headers: { "Retry-After": "290" },
    });
    const { user } = renderWithProviders(<SignInForm onSignedIn={vi.fn()} />);

    await fillIn(user, "ann@example.com", "correct horse");

    expect(await screen.findByText("Too many sign-in attempts. Try again in 5 minutes.")).toBeInTheDocument();
  });

  it("shows a toast for other failures", async () => {
    mockBackend({ status: 502, body: {} });
    const { user } = renderWithProviders(<SignInForm onSignedIn={vi.fn()} />);

    await fillIn(user, "ann@example.com", "correct horse");

    await waitFor(() => expect(toastError).toHaveBeenCalledWith("Signing in didn't work. Try again."));
  });

  it("links to sign-up only while it is open", async () => {
    mockBackend({ status: 500, body: {} }, true);
    renderWithProviders(<SignInForm onSignedIn={vi.fn()} />);
    expect(await screen.findByRole("link", { name: "Sign up" })).toHaveAttribute("href", "/signup");
  });

  it("has no sign-up link while sign-up is closed", async () => {
    const fetchMock = mockBackend({ status: 500, body: {} }, false);
    renderWithProviders(<SignInForm onSignedIn={vi.fn()} />);
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    expect(screen.queryByRole("link", { name: "Sign up" })).not.toBeInTheDocument();
  });

  it("offers a sign-in link and a password reset while email is set up", async () => {
    mockBackend({ status: 500, body: {} }, false, true);
    renderWithProviders(<SignInForm onSignedIn={vi.fn()} />);
    expect(await screen.findByRole("link", { name: "Email me a sign-in link" })).toHaveAttribute("href", "/login/link");
    expect(screen.getByRole("link", { name: "Forgot your password?" })).toHaveAttribute("href", "/reset-password");
  });

  it("offers no links without email", async () => {
    const fetchMock = mockBackend({ status: 500, body: {} }, true, false);
    renderWithProviders(<SignInForm onSignedIn={vi.fn()} />);
    await screen.findByRole("link", { name: "Sign up" });
    expect(fetchMock).toHaveBeenCalled();
    expect(screen.queryByRole("link", { name: "Email me a sign-in link" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Forgot your password?" })).not.toBeInTheDocument();
  });
});
