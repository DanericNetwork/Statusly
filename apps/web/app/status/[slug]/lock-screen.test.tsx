import { screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { LockedStatusPage } from "@/lib/public-status";
import { renderWithProviders } from "@/test/render";

import { LockScreen } from "./lock-screen";

const router = { refresh: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));

const PAGE: LockedStatusPage = {
  title: "Acme Cloud",
  theme: "dark",
  accent_color: "#2563eb",
  logo_url: "/api/public/status/acme/logo?v=1",
  favicon_url: null,
};

// The backend: "open sesame" unlocks "acme", "slow" has had too many tries,
// anything else is wrong. The signed-in list the edit link reads answers a
// visitor's 401.
function mockBackend() {
  const fetchMock = vi.fn(async (url: string, init: RequestInit = {}) => {
    const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });
    if (url === "/api/status-pages") return json(401, {});
    if (url === "/api/public/status/acme/unlock" && init.method === "POST") {
      const { password } = JSON.parse(init.body as string) as { password: string };
      if (password === "open sesame") return new Response(null, { status: 204 });
      if (password === "slow") return json(429, { error: "Too many attempts." });
      return json(422, { error: "Wrong password.", code: "wrong_password", fields: { password: "Wrong password." } });
    }
    return json(404, { error: "not found" });
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

beforeEach(() => router.refresh.mockReset());
afterEach(() => vi.unstubAllGlobals());

describe("LockScreen", () => {
  it("shows the page's title and logo in its theme, and nothing else of it", () => {
    mockBackend();
    const { container } = renderWithProviders(<LockScreen slug="acme" page={PAGE} linkFailed={false} />);
    expect(screen.getByRole("heading", { name: "Acme Cloud" })).toBeInTheDocument();
    expect(container.querySelector(".sl-logo")).toHaveAttribute("src", "/api/public/status/acme/logo?v=1");
    expect(container.querySelector(".sl-page")).toHaveClass("dark");
    expect(container.querySelector(".sl-lock")).not.toBeNull();
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
  });

  it("says that a wrong password isn't right, and opens the page with the right one", async () => {
    const fetchMock = mockBackend();
    const { user } = renderWithProviders(<LockScreen slug="acme" page={PAGE} linkFailed={false} />);

    await user.type(screen.getByLabelText("Password"), "guess{Enter}");
    expect(await screen.findByText("That password isn't right.")).toBeInTheDocument();
    expect(router.refresh).not.toHaveBeenCalled();

    await user.clear(screen.getByLabelText("Password"));
    await user.type(screen.getByLabelText("Password"), "open sesame");
    await user.click(screen.getByRole("button", { name: "Open page" }));
    await waitFor(() => expect(router.refresh).toHaveBeenCalledTimes(1));
    expect(fetchMock).toHaveBeenLastCalledWith(
      "/api/public/status/acme/unlock",
      expect.objectContaining({ method: "POST", body: JSON.stringify({ password: "open sesame" }) }),
    );
  });

  it("asks to wait after too many tries", async () => {
    mockBackend();
    const { user } = renderWithProviders(<LockScreen slug="acme" page={PAGE} linkFailed={false} />);
    await user.type(screen.getByLabelText("Password"), "slow{Enter}");
    expect(await screen.findByText("Too many tries. Wait a few minutes and try again.")).toBeInTheDocument();
  });

  it("says when a share link's password didn't work", () => {
    mockBackend();
    renderWithProviders(<LockScreen slug="acme" page={PAGE} linkFailed />);
    expect(screen.getByText(/The password in your link doesn't work/)).toBeInTheDocument();
  });
});
