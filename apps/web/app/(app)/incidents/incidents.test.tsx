import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Incident } from "@/lib/incidents";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { Incidents } from "./incidents";
import { pickOption } from "@/test/select";

const router = { push: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const OPEN: Incident = {
  id: 4,
  title: "Website responds slowly",
  impact: "minor",
  status: "identified",
  started_at: "2026-12-01T09:55:00Z",
  resolved_at: null,
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-01T10:00:00Z",
  monitors: [{ id: 1, name: "Website" }],
  status_pages: [],
};

const RESOLVED: Incident = {
  ...OPEN,
  id: 3,
  title: "Database unreachable",
  impact: "critical",
  status: "resolved",
  resolved_at: "2026-11-20T12:00:00Z",
  monitors: [],
};

type Call = { method: string; url: string; body: unknown };

// The backend with `incidents`, two monitors and one status page. POST
// answers 422 for the title "Taken", else the new incident.
function mockBackend(incidents: Incident[]) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (url === "/api/incidents" && method === "GET") return json(200, { incidents });
      if (url === "/api/monitors") return json(200, { monitors: [{ id: 2, name: "Mail" }, { id: 1, name: "Website" }] });
      if (url === "/api/status-pages") return json(200, { status_pages: [{ id: 5, title: "Acme Cloud", slug: "acme" }] });
      if (url === "/api/incidents" && method === "POST") {
        if (body.title === "Taken") {
          return json(422, {
            error: "Check the highlighted fields.",
            fields: { title: "Use another title.", monitor_ids: "One of these monitors doesn't exist." },
          });
        }
        return json(201, { incident: { ...OPEN, id: 9, title: body.title, updates: [] } });
      }
      return json(404, { error: "Not found." });
    }),
  );
  return calls;
}

const posts = (calls: Call[]) => calls.filter((c) => c.method === "POST" && c.url === "/api/incidents");

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  router.push.mockClear();
});

describe("Incidents", () => {
  it("lists open and resolved incidents apart", async () => {
    mockBackend([OPEN, RESOLVED]);
    renderWithProviders(<Incidents />);

    const open = await screen.findByRole("table", { name: "Open" });
    const row = within(open).getByText("Website responds slowly").closest("tr")!;
    expect(within(row).getByRole("link", { name: "Website responds slowly" })).toHaveAttribute("href", "/incidents/4");
    expect(row).toHaveTextContent("Minor");
    expect(row).toHaveTextContent("Identified");
    expect(row).toHaveTextContent("Website");

    const resolved = screen.getByRole("table", { name: "Resolved" });
    expect(within(resolved).getByText("Database unreachable").closest("tr")).toHaveTextContent("Critical");
    expect(within(open).queryByText("Database unreachable")).not.toBeInTheDocument();
  });

  it("says so when there are none", async () => {
    mockBackend([]);
    renderWithProviders(<Incidents />);
    expect(await screen.findByText("No incidents yet.")).toBeInTheDocument();
  });

  it("creates an incident with its monitors and status pages, and opens it", async () => {
    const calls = mockBackend([]);
    const { user } = renderWithProviders(<Incidents />);

    await user.click(await screen.findByRole("button", { name: "Create incident" }));
    const dialog = screen.getByRole("dialog");
    await user.type(within(dialog).getByLabelText("Title"), "Mail is down");
    await pickOption(user, within(dialog).getByLabelText("Impact"), "Major");
    await user.type(within(dialog).getByLabelText("First message"), "We are looking into it.");
    await user.click(await within(dialog).findByRole("checkbox", { name: "Mail" }));
    await user.click(within(dialog).getByRole("checkbox", { name: "Acme Cloud" }));
    await user.click(within(dialog).getByRole("button", { name: "Create incident" }));

    await waitFor(() => expect(router.push).toHaveBeenCalledWith("/incidents/9"));
    expect(posts(calls).map((c) => c.body)).toEqual([
      { title: "Mail is down", impact: "major", message: "We are looking into it.", monitor_ids: [2], status_page_ids: [5] },
    ]);
  });

  it("shows the backend's field problems on the fields", async () => {
    const calls = mockBackend([]);
    const { user } = renderWithProviders(<Incidents />);

    await user.click(await screen.findByRole("button", { name: "Create incident" }));
    const dialog = screen.getByRole("dialog");
    await user.type(within(dialog).getByLabelText("Title"), "Taken");
    await user.type(within(dialog).getByLabelText("First message"), "Something.");
    await user.click(within(dialog).getByRole("button", { name: "Create incident" }));

    expect(await within(dialog).findByText("Use another title.")).toBeInTheDocument();
    expect(within(dialog).getByText("One of these monitors doesn't exist.")).toBeInTheDocument();
    expect(within(dialog).getByLabelText("Title")).toHaveAttribute("aria-invalid", "true");
    expect(posts(calls)).toHaveLength(1);
    expect(router.push).not.toHaveBeenCalled();
  });

  it("asks for a title and a message before sending", async () => {
    const calls = mockBackend([]);
    const { user } = renderWithProviders(<Incidents />);

    await user.click(await screen.findByRole("button", { name: "Create incident" }));
    const dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("button", { name: "Create incident" }));

    expect(await within(dialog).findByText("Enter a title.")).toBeInTheDocument();
    expect(within(dialog).getByText("Enter a message.")).toBeInTheDocument();
    expect(posts(calls)).toEqual([]);
  });
});
