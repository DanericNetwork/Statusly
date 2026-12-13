import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { IncidentDetail, IncidentStatus, IncidentUpdate } from "@/lib/incidents";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { IncidentTimeline } from "./incident";
import { pickOption } from "@/test/select";

const router = { push: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));
const toastError = vi.fn();
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: (...a: unknown[]) => toastError(...a) } }));

function update(id: number, status: IncidentStatus, message: string): IncidentUpdate {
  const at = `2026-12-01T10:0${id}:00Z`;
  return { id, status, message, author: { id: 1, email: "ops@example.com" }, created_at: at, updated_at: at };
}

const INCIDENT: IncidentDetail = {
  id: 4,
  title: "Website responds slowly",
  impact: "minor",
  status: "investigating",
  started_at: "2026-12-01T09:55:00Z",
  resolved_at: null,
  created_at: "2026-12-01T10:01:00Z",
  updated_at: "2026-12-01T10:01:00Z",
  monitors: [{ id: 1, name: "Website" }],
  status_pages: [{ id: 2, title: "Acme Cloud", slug: "acme" }],
  updates: [update(1, "investigating", "We are looking into it.")],
};

type Call = { method: string; url: string; body: unknown };

// The backend with one stored incident. A posted update goes last, and the
// incident follows its status, as the backend does.
function mockBackend(start: IncidentDetail = INCIDENT) {
  let incident = start;
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (method === "GET" && url === "/api/incidents/4") return json(200, { incident });
      if (method === "POST" && url === "/api/incidents/4/updates") {
        const added = update(incident.updates.length + 1, body.status, body.message);
        incident = {
          ...incident,
          status: added.status,
          resolved_at: added.status === "resolved" ? added.created_at : null,
          updates: [...incident.updates, added],
        };
        return json(201, { incident });
      }
      if (method === "DELETE" && url === "/api/incidents/4/updates/1") {
        return json(409, { error: "An incident keeps at least one update.", code: "last_update" });
      }
      return json(404, { error: "Not found." });
    }),
  );
  return calls;
}

// The messages on the timeline, top to bottom.
const timeline = () =>
  within(screen.getByRole("list", { name: "Timeline" }))
    .getAllByRole("listitem")
    .map((item) => item.querySelector("p")?.textContent);

const header = () => screen.getByRole("heading", { level: 1 }).parentElement!;

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  toastError.mockClear();
});

describe("IncidentTimeline", () => {
  it("shows the incident with its monitors and status pages", async () => {
    mockBackend();
    renderWithProviders(<IncidentTimeline id="4" />);

    expect(await screen.findByRole("heading", { name: "Website responds slowly" })).toBeInTheDocument();
    expect(within(header()).getByText("Investigating")).toBeInTheDocument();
    expect(within(header()).getByText("Minor")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Website" })).toHaveAttribute("href", "/monitors/1");
    expect(screen.getByRole("link", { name: "Acme Cloud" })).toHaveAttribute("href", "/status-pages/2");
    expect(timeline()).toEqual(["We are looking into it."]);
  });

  it("posts two updates, the second resolving it, and shows the whole timeline in order", async () => {
    const calls = mockBackend();
    const { user } = renderWithProviders(<IncidentTimeline id="4" />);
    await screen.findByRole("heading", { name: "Website responds slowly" });

    expect(screen.getByLabelText("Status")).toHaveTextContent("Investigating");
    await pickOption(user, screen.getByLabelText("Status"), "Identified");
    await user.type(screen.getByLabelText("Message"), "A disk is full.");
    await user.click(screen.getByRole("button", { name: "Post update" }));
    await waitFor(() => expect(timeline()).toEqual(["A disk is full.", "We are looking into it."]));
    expect(within(header()).getByText("Identified")).toBeInTheDocument();

    // The form starts again from the new status, with an empty message.
    expect(screen.getByLabelText("Status")).toHaveTextContent("Identified");
    expect(screen.getByLabelText("Message")).toHaveValue("");
    await pickOption(user, screen.getByLabelText("Status"), "Resolved");
    await user.type(screen.getByLabelText("Message"), "The disk has room again.");
    await user.click(screen.getByRole("button", { name: "Post update" }));

    await waitFor(() =>
      expect(timeline()).toEqual(["The disk has room again.", "A disk is full.", "We are looking into it."]),
    );
    expect(within(header()).getByText("Resolved")).toBeInTheDocument();
    expect(within(header()).getByText(/^Resolved Dec/)).toBeInTheDocument();
    expect(calls.filter((c) => c.method === "POST" && c.url.startsWith("/api/incidents"))).toEqual([
      { method: "POST", url: "/api/incidents/4/updates", body: { status: "identified", message: "A disk is full." } },
      { method: "POST", url: "/api/incidents/4/updates", body: { status: "resolved", message: "The disk has room again." } },
    ]);
  });

  it("shows HTML in a message as text", async () => {
    const message = "Hello <script>alert(1)</script> **world**\n\n<script>alert(2)</script>";
    mockBackend({ ...INCIDENT, updates: [update(1, "investigating", message)] });
    renderWithProviders(<IncidentTimeline id="4" />);
    await screen.findByRole("heading", { name: "Website responds slowly" });

    const list = screen.getByRole("list", { name: "Timeline" });
    expect(within(list).getByText(/<script>alert\(1\)<\/script>/)).toBeInTheDocument();
    expect(within(list).getByText(/<script>alert\(2\)<\/script>/)).toBeInTheDocument();
    expect(within(list).getByText("world").tagName).toBe("STRONG");
    expect(list.querySelector("script")).toBeNull();
  });

  it("drops javascript: links", async () => {
    mockBackend({ ...INCIDENT, updates: [update(1, "investigating", "[click](javascript:alert(1)) or [docs](https://example.com)")] });
    renderWithProviders(<IncidentTimeline id="4" />);
    await screen.findByRole("heading", { name: "Website responds slowly" });

    expect(screen.getByRole("link", { name: "docs" })).toHaveAttribute("href", "https://example.com");
    expect(screen.queryByRole("link", { name: "click" })).not.toBeInTheDocument();
  });

  it("explains that the only update can't be deleted", async () => {
    mockBackend();
    const { user } = renderWithProviders(<IncidentTimeline id="4" />);
    await screen.findByRole("heading", { name: "Website responds slowly" });

    await user.click(screen.getByRole("button", { name: "Actions for this update" }));
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "Delete" }));

    await waitFor(() =>
      expect(toastError).toHaveBeenCalledWith("An incident keeps at least one update. Delete the incident instead."),
    );
    expect(timeline()).toEqual(["We are looking into it."]);
  });

  it("says when the incident doesn't exist", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ error: "Not found." }), { status: 404 })));
    renderWithProviders(<IncidentTimeline id="9" />);
    expect(await screen.findByText("This incident doesn't exist.")).toBeInTheDocument();
  });
});
