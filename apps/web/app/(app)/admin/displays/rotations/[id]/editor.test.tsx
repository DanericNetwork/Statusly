import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Display } from "@/lib/displays";
import type { Rotation } from "@/lib/rotations";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { RotationEditor } from "./editor";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

function display(id: number, name: string, access: Display["access"]): Display {
  return {
    id,
    slug: name.toLowerCase(),
    name,
    template: "overview",
    access,
    theme: "dark",
    low_power: false,
    pixel_shift: true, alert: "off", alert_repeat_minutes: 0,
    dim_schedule: null,
    created_at: "2026-12-01T10:00:00Z",
    updated_at: "2026-12-01T10:00:00Z",
  };
}

const DISPLAYS = [display(1, "Lobby", "public"), display(2, "NOC", "token"), display(3, "Wall", "public")];

const OFFICE: Rotation = {
  id: 7,
  slug: "office",
  name: "Office",
  access: "token",
  stop_on_problem: true,
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-01T10:00:00Z",
  items: [
    { display_id: 1, seconds: 30 },
    { display_id: 2, seconds: 60 },
  ],
};

type Call = { method: string; url: string; body: unknown };

function mockBackend() {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (url === "/api/displays") return json(200, { displays: DISPLAYS });
      if (url === "/api/display-rotations/7" && method === "GET") return json(200, { rotation: OFFICE });
      if (url === "/api/display-rotations/7/tokens") return json(200, { tokens: [] });
      if (url === "/api/display-rotations/7" && method === "PATCH") return json(200, { rotation: { ...OFFICE, ...(body as object) } });
      return json(404, { error: "not found" });
    }),
  );
  return calls;
}

beforeEach(() => {
  resetCsrfToken();
  toastSuccess.mockReset();
  toastError.mockReset();
});

afterEach(() => vi.unstubAllGlobals());

const rows = () => within(screen.getByRole("list")).getAllByRole("listitem");

describe("RotationEditor", () => {
  it("edits the displays, their order and times, and saves them with the settings", async () => {
    const calls = mockBackend();
    const user = userEvent.setup();
    renderWithProviders(<RotationEditor id="7" />);
    await screen.findByRole("heading", { name: "Office" });
    expect(rows().map((r) => r.textContent)).toEqual([expect.stringContaining("Lobby"), expect.stringContaining("NOC")]);

    await user.click(screen.getByRole("button", { name: "Move NOC up" }));
    const seconds = screen.getByRole("spinbutton", { name: "Seconds to show Lobby" });
    await user.clear(seconds);
    await user.type(seconds, "45");
    await user.click(screen.getByRole("switch", { name: "Stop on problem" }));
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(toastSuccess).toHaveBeenCalled());
    const patch = calls.find((c) => c.method === "PATCH");
    expect(patch?.body).toEqual({
      name: "Office",
      slug: "office",
      access: "token",
      stop_on_problem: false,
      items: [
        { display_id: 2, seconds: 60 },
        { display_id: 1, seconds: 45 },
      ],
    });
  });

  it("won't save a public rotation with a display that needs a token, or a time out of range", async () => {
    const calls = mockBackend();
    const user = userEvent.setup();
    renderWithProviders(<RotationEditor id="7" />);
    await screen.findByRole("heading", { name: "Office" });

    await user.click(screen.getByRole("radio", { name: /Public link/ }));
    expect(screen.getByText(/This display needs a token/)).toBeInTheDocument();
    const seconds = screen.getByRole("spinbutton", { name: "Seconds to show Lobby" });
    await user.clear(seconds);
    await user.type(seconds, "2");
    expect(screen.getByText("Use 5 to 3600 seconds.")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(calls.some((c) => c.method === "PATCH")).toBe(false);

    await user.click(screen.getByRole("button", { name: "Remove NOC" }));
    await user.clear(seconds);
    await user.type(seconds, "20");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls.some((c) => c.method === "PATCH")).toBe(true));
  });
});
