import { fireEvent, screen, within } from "@testing-library/react";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it, vi } from "vitest";

import type { PublicDay, PublicIncident, PublicStatusPage } from "@/lib/public-status";
import { expectDocumentedHooks, THEME_VARIABLES } from "@/test/css-hooks";
import { renderWithProviders } from "@/test/render";

import { StatusPageView } from "./status-page-view";
import { AVAILABLE_STYLES } from "./styles";

// 90 days ending 2026-12-11; day(i) gives the checks, up and response time
// of day i (0 is the oldest). No day has down time.
function history(day: (i: number) => Omit<PublicDay, "at" | "incidents" | "down_seconds">): PublicDay[] {
  return Array.from({ length: 90 }, (_, i) => ({
    at: new Date(Date.UTC(2026, 8, 13 + i)).toISOString(),
    incidents: [],
    down_seconds: 0,
    ...day(i),
  }));
}

const none = { checks: 0, up: 0, latency_ms: null };

const INCIDENT: PublicIncident = {
  title: "Slow API responses",
  impact: "major",
  status: "identified",
  started_at: "2026-12-11T08:00:00Z",
  resolved_at: null,
  monitors: ["API"],
  updates: [{ status: "identified", message: "A **database** index is missing.", created_at: "2026-12-11T08:30:00Z" }],
};

const PAGE: PublicStatusPage = {
  title: "Acme Cloud",
  description: "Our services.",
  header_html: "",
  footer_html: "<p>Questions? Mail us.</p>",
  style: "bars",
  theme: "light",
  accent_color: "#2563eb",
  show_uptime: true,
  show_response_times: true,
  history_days: 90,
  logo_url: null,
  custom_css_url: null,
  status: "partial_outage",
  incidents: [INCIDENT],
  maintenance: [
    {
      title: "Database upgrade",
      description: "The portal may be slow.",
      starts_at: "2026-12-13T01:00:00Z",
      ends_at: "2026-12-13T03:00:00Z",
      active: false,
      monitors: ["Customer portal", "API"],
    },
  ],
  groups: [
    {
      name: "Websites",
      monitors: [
        {
          // Down for a while two months ago, up since, with a gap in its
          // response times on day 85.
          name: "Customer portal",
          status: "up",
          url: null, incident_impact: null,
          uptime: 97.5,
          latency_ms: 120,
          days: history((i) =>
            i < 80 ? none : i === 85 ? { checks: 0, up: 0, latency_ms: null } : { checks: 24, up: 24, latency_ms: 100 + (i % 4) * 20 },
          ),
        },
        {
          name: "API",
          status: "down",
          url: null, incident_impact: "major",
          uptime: 50,
          latency_ms: 300,
          days: history((i) => (i < 88 ? none : { checks: 4, up: i === 89 ? 0 : 4, latency_ms: 300 })),
        },
      ],
    },
    {
      name: "",
      monitors: [{ name: "Legacy", status: "maintenance", url: null, incident_impact: null, uptime: null, latency_ms: null, days: history(() => none) }],
    },
  ],
};

describe("StatusPageView", () => {
  describe.each(AVAILABLE_STYLES)("the %s style", (style) => {
    it.each(["light", "dark"] as const)("renders in %s mode", (theme) => {
      const { container } = renderWithProviders(<StatusPageView page={{ ...PAGE, style, theme }} />);
      // The page itself; the theme provider puts its script before it.
      expect(container.querySelector(":scope > div")).toMatchSnapshot();
    });

    it("shares the banner and footer, and hides uptime and response times when the page does", () => {
      renderWithProviders(<StatusPageView page={{ ...PAGE, style, show_uptime: false, show_response_times: false }} />);
      expect(screen.getByRole("status")).toHaveTextContent("Some systems are down");
      expect(screen.getByRole("contentinfo")).toHaveTextContent("Questions? Mail us.");
      expect(screen.getByText("Customer portal")).toBeInTheDocument();
      expect(screen.queryByText(/uptime|in 30 days/)).not.toBeInTheDocument();
      expect(screen.queryByText(/avg\./)).not.toBeInTheDocument();
    });

    it("links a monitor's URL under its name when the page shows it", () => {
      const groups = [{ name: "", monitors: [{ ...PAGE.groups[0].monitors[0], url: "https://example.com/health" }] }];
      renderWithProviders(<StatusPageView page={{ ...PAGE, style, groups }} />);
      expect(screen.getByRole("link", { name: "https://example.com/health" })).toHaveAttribute("href", "https://example.com/health");
    });

    it("puts the header and footer HTML in their wrappers as it is", () => {
      const { container } = renderWithProviders(
        <StatusPageView page={{ ...PAGE, style, header_html: '<a href="https://example.com" class="home">Main site</a>' }} />,
      );
      const header = container.querySelector(".sl-custom-header")!;
      expect(header.nextElementSibling).toHaveClass("sl-header");
      expect(screen.getByRole("link", { name: "Main site" })).toHaveAttribute("href", "https://example.com");
      expect(header.querySelector("a.home")).not.toBeNull();
      expect(container.querySelector(".sl-footer > .sl-custom-footer")!.innerHTML).toBe("<p>Questions? Mail us.</p>");
    });

    it("leaves the header and footer out when the page has no HTML for them", () => {
      const { container } = renderWithProviders(<StatusPageView page={{ ...PAGE, style, footer_html: "" }} />);
      expect(container.querySelector(".sl-custom-header, .sl-footer, .sl-custom-footer")).toBeNull();
      expect(screen.queryByRole("contentinfo")).not.toBeInTheDocument();
    });

    it("has every documented CSS hook", () => {
      const full = renderWithProviders(
        <StatusPageView
          page={{ ...PAGE, style, logo_url: "/logo.svg", header_html: "<p>Main site</p>" }}
          toolbar={<span>Updated</span>}
          historyHref="/status/acme/history"
        />,
      ).container;
      // Pointing at a day of a bar shows its tooltip.
      const bar = full.querySelector(".sl-bar-days");
      if (bar) {
        vi.spyOn(bar, "getBoundingClientRect").mockReturnValue(new DOMRect(0, 0, 900, 32));
        fireEvent.pointerDown(bar, { clientX: 895 });
      }
      const empty = renderWithProviders(<StatusPageView page={{ ...PAGE, style, groups: [] }} />).container;

      expectDocumentedHooks([full, empty], style);
      const root = full.querySelector(".sl-page");
      expect(root).toHaveAttribute("data-style", style);
      expect(root).toHaveAttribute("data-theme", "light");
      expect(full.querySelector(".sl-banner")).toHaveAttribute("data-status", "partial_outage");
      expect(full.querySelector(".sl-incident")).toHaveAttribute("data-impact", "major");
    });

    it("shows the incidents and maintenance above the monitors, and marks the monitors they affect", () => {
      renderWithProviders(<StatusPageView page={{ ...PAGE, style }} />);
      const notices = screen.getByRole("region", { name: "Incidents and maintenance" });
      const [incident, maintenance] = within(notices).getAllByRole("article");
      expect(within(incident).getByRole("heading", { name: "Slow API responses" })).toBeInTheDocument();
      expect(incident).toHaveTextContent("Major impact · Identified");
      expect(within(incident).getByText("database").tagName).toBe("STRONG");
      expect(incident).toHaveTextContent("Affects API");
      expect(within(maintenance).getByRole("heading", { name: "Database upgrade" })).toBeInTheDocument();
      expect(maintenance).toHaveTextContent("Scheduled maintenance");
      expect(maintenance).toHaveTextContent("Affects Customer portal and API");
      // The notices come before the monitors.
      expect(notices.compareDocumentPosition(screen.getByText("Customer portal", { selector: ":not(article *)" }))).toBe(
        Node.DOCUMENT_POSITION_FOLLOWING,
      );
      // Only the affected monitor is marked; the one in maintenance says so.
      expect(screen.getAllByText("Ongoing incident")).toHaveLength(1);
      expect(screen.getAllByText("Under maintenance").length).toBeGreaterThan(0);
    });
  });

  it("shows maintenance times in the visitor's time zone, not the site's", () => {
    const resolved = Intl.DateTimeFormat.prototype.resolvedOptions;
    const spy = vi.spyOn(Intl.DateTimeFormat.prototype, "resolvedOptions").mockImplementation(function (this: Intl.DateTimeFormat) {
      return { ...resolved.call(this), timeZone: "America/New_York" };
    });
    try {
      renderWithProviders(<StatusPageView page={PAGE} />);
      const maintenance = screen.getAllByRole("article")[1];
      // 01:00 to 03:00 UTC is the evening before in New York.
      expect(maintenance.textContent?.replace(/\s+/g, " ")).toContain("Dec 12, 8:00 PM – 10:00 PM EST");
    } finally {
      spy.mockRestore();
    }
  });

  it("shows an open incident's latest update, with the earlier ones folded away", () => {
    const updates: PublicIncident["updates"] = [
      { status: "monitoring", message: "A fix is out.", created_at: "2026-12-11T10:00:00Z" },
      { status: "identified", message: "Found it.", created_at: "2026-12-11T09:00:00Z" },
      { status: "investigating", message: "Looking into it.", created_at: "2026-12-11T08:00:00Z" },
    ];
    renderWithProviders(<StatusPageView page={{ ...PAGE, maintenance: [], incidents: [{ ...INCIDENT, status: "monitoring", updates }] }} />);
    const incident = screen.getByRole("article");
    expect(incident).toHaveTextContent("A fix is out.");
    const earlier = within(incident).getByText("2 earlier updates").closest("details")!;
    expect(earlier).not.toHaveAttribute("open");
    expect(earlier).toHaveTextContent("Found it.");
    expect(earlier).toHaveTextContent("Looking into it.");
  });

  it("shows no notices without incidents or maintenance", () => {
    renderWithProviders(<StatusPageView page={{ ...PAGE, status: "degraded", incidents: [], maintenance: [] }} />);
    expect(screen.queryByRole("region", { name: "Incidents and maintenance" })).not.toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("Some systems have problems");
  });

  it("shows the list's uptime over the last 30 days, whatever the page's history", () => {
    const page: PublicStatusPage = {
      ...PAGE,
      style: "list",
      groups: [
        {
          name: "",
          monitors: [
            {
              name: "Portal",
              status: "up",
              url: null, incident_impact: null,
              uptime: 50,
              latency_ms: null,
              // All down for 60 days, then all up.
              days: history((i) => ({ checks: 10, up: i < 60 ? 0 : 10, latency_ms: null })),
            },
            { name: "Legacy", status: "paused", url: null, incident_impact: null, uptime: null, latency_ms: null, days: history(() => none) },
          ],
        },
      ],
    };
    renderWithProviders(<StatusPageView page={page} />);
    const rows = screen.getAllByRole("listitem");
    expect(rows[0]).toHaveTextContent("100% in 30 days");
    expect(rows[1]).toHaveTextContent("No checks in the last 30 days");
  });

  it("draws the cards' sparkline only for monitors with response times, broken where a day has none", () => {
    renderWithProviders(<StatusPageView page={{ ...PAGE, style: "cards" }} />);
    const [portal, api, legacy] = screen.getAllByRole("listitem");
    expect(within(portal).getByText("avg. 120 ms")).toBeInTheDocument();
    // Days 80 to 84, then 86 to 89: two pieces of line.
    expect(portal.querySelector("svg:not(.lucide) path")?.getAttribute("d")?.match(/M/g)).toHaveLength(2);
    // All days alike: a flat line through the middle.
    expect(api.querySelector("svg:not(.lucide) path")?.getAttribute("d")).toBe("M98.88 16L98.88 16L100 16");
    expect(legacy.querySelector("svg")).toBeNull();
  });

  it("takes its colours, corners and font from the documented theme variables", () => {
    // The page's root sets every documented variable from the theme, and
    // points the theme's tokens inside it back at them, so that overriding
    // one restyles every style.
    const css = readFileSync(join(import.meta.dirname, "../../app/globals.css"), "utf8");
    const theme = css.slice(css.indexOf("@utility status-theme {"), css.indexOf("@utility label-caps"));
    const defined = [...theme.matchAll(/^\s*(--sl-[a-z-]+):/gm)].map((m) => m[1]);
    expect(defined.toSorted()).toEqual(THEME_VARIABLES.toSorted());
    for (const variable of THEME_VARIABLES) expect(theme).toContain(`var(${variable})`);

    const { container } = renderWithProviders(<StatusPageView page={PAGE} />);
    expect(container.querySelector(".sl-page")).toHaveClass("status-theme");
  });
});
