import { screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import type { PublicHistory, PublishedStatusPage } from "@/lib/public-status";
import { expectDocumentedHooks } from "@/test/css-hooks";
import { renderWithProviders } from "@/test/render";

import { StatusHistory } from "./history";

vi.mock("next/navigation", () => ({ useRouter: () => ({ refresh: vi.fn() }) }));

const PAGE: PublishedStatusPage = {
  title: "Acme Cloud",
  description: "",
  header_html: "",
  footer_html: "",
  style: "bars",
  theme: "light",
  accent_color: null,
  show_uptime: true,
  show_response_times: false,
  history_days: 30,
  noindex: false,
  logo_url: null,
  custom_css_url: null,
  favicon_url: null,
  status: "operational",
  incidents: [],
  maintenance: [],
  groups: [],
};

const HISTORY: PublicHistory = {
  page: 2,
  pages: 3,
  items: [
    {
      maintenance: {
        title: "Database upgrade",
        description: "",
        starts_at: "2026-12-10T01:00:00Z",
        ends_at: "2026-12-10T02:00:00Z",
        active: false,
        monitors: ["API"],
      },
    },
    {
      incident: {
        title: "Slow logins",
        impact: "critical",
        status: "resolved",
        started_at: "2026-12-01T08:00:00Z",
        resolved_at: "2026-12-01T09:30:00Z",
        monitors: [],
        updates: [
          { status: "resolved", message: "Fixed.", created_at: "2026-12-01T09:30:00Z" },
          { status: "investigating", message: "Looking into it.", created_at: "2026-12-01T08:00:00Z" },
        ],
      },
    },
  ],
};

describe("StatusHistory", () => {
  it("shows past incidents with their whole timeline and finished maintenance", () => {
    renderWithProviders(<StatusHistory slug="acme" page={PAGE} history={HISTORY} />);
    expect(screen.getByRole("heading", { level: 1, name: "Acme Cloud" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Current status" })).toHaveAttribute("href", "/status/acme");
    const [maintenance, incident] = screen.getAllByRole("article");
    expect(maintenance).toHaveTextContent("Maintenance completed");
    expect(maintenance.textContent?.replace(/\s+/g, " ")).toContain("Dec 10, 1:00 AM – 2:00 AM UTC");
    expect(within(incident).getByRole("heading", { level: 3, name: "Slow logins" })).toBeInTheDocument();
    expect(incident).toHaveTextContent("Critical impact · Resolved");
    // Every update shows, none folded away.
    expect(within(incident).getAllByRole("listitem")).toHaveLength(2);
    expect(incident.querySelector("details")).toBeNull();
  });

  it("has every documented CSS hook", () => {
    const full = renderWithProviders(
      <StatusHistory
        slug="acme"
        page={{ ...PAGE, logo_url: "/logo.svg", description: "Our services.", header_html: "<p>Main site</p>", footer_html: "<p>Questions? Mail us.</p>" }}
        history={{
          ...HISTORY,
          items: HISTORY.items.map((item) =>
            "maintenance" in item ? { maintenance: { ...item.maintenance, description: "Faster queries." } } : item,
          ),
        }}
      />,
    ).container;
    const empty = renderWithProviders(<StatusHistory slug="acme" page={PAGE} history={{ page: 1, pages: 1, items: [] }} />).container;
    expectDocumentedHooks([full, empty], "history");
  });

  it("links to the editor when signed in", async () => {
    vi.stubGlobal("fetch", async () => new Response(JSON.stringify({ status_pages: [{ id: 7, slug: "acme" }] })));
    try {
      renderWithProviders(<StatusHistory slug="acme" page={PAGE} history={HISTORY} />);
      expect(await screen.findByRole("link", { name: "Edit status page" })).toHaveAttribute("href", "/status-pages/7");
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it("links to the newer and older pages", () => {
    renderWithProviders(<StatusHistory slug="acme" page={PAGE} history={HISTORY} />);
    const nav = screen.getByRole("navigation", { name: "History pages" });
    expect(nav).toHaveTextContent("Page 2 of 3");
    expect(within(nav).getByRole("link", { name: "Newer" })).toHaveAttribute("href", "/status/acme/history");
    expect(within(nav).getByRole("link", { name: "Older" })).toHaveAttribute("href", "/status/acme/history?page=3");
  });

  it("says when nothing ended in the last 90 days", () => {
    renderWithProviders(<StatusHistory slug="acme" page={PAGE} history={{ page: 1, pages: 1, items: [] }} />);
    expect(screen.getByText("No incidents or maintenance in the last 90 days.")).toBeInTheDocument();
    expect(screen.queryByRole("navigation")).not.toBeInTheDocument();
  });
});
