import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import type { PublicDay, PublicStatusPage } from "@/lib/public-status";
import { renderWithProviders } from "@/test/render";

import { StatusPageView } from "./status-page-view";
import { AVAILABLE_STYLES } from "./styles";

// 90 days ending 2026-12-11; day(i) gives the checks, up and response time
// of day i (0 is the oldest).
function history(day: (i: number) => Omit<PublicDay, "at">): PublicDay[] {
  return Array.from({ length: 90 }, (_, i) => ({ at: new Date(Date.UTC(2026, 8, 13 + i)).toISOString(), ...day(i) }));
}

const none = { checks: 0, up: 0, latency_ms: null };

const PAGE: PublicStatusPage = {
  title: "Acme Cloud",
  description: "Our services.",
  footer_text: "Questions? Mail us.",
  style: "bars",
  theme: "light",
  accent_color: "#2563eb",
  show_uptime: true,
  show_response_times: true,
  history_days: 90,
  logo_url: null,
  status: "partial_outage",
  groups: [
    {
      name: "Websites",
      monitors: [
        {
          // Down for a while two months ago, up since, with a gap in its
          // response times on day 85.
          name: "Customer portal",
          status: "up",
          uptime: 97.5,
          latency_ms: 120,
          days: history((i) =>
            i < 80 ? none : i === 85 ? { checks: 0, up: 0, latency_ms: null } : { checks: 24, up: 24, latency_ms: 100 + (i % 4) * 20 },
          ),
        },
        {
          name: "API",
          status: "down",
          uptime: 50,
          latency_ms: 300,
          days: history((i) => (i < 88 ? none : { checks: 4, up: i === 89 ? 0 : 4, latency_ms: 300 })),
        },
      ],
    },
    { name: "", monitors: [{ name: "Legacy", status: "paused", uptime: null, latency_ms: null, days: history(() => none) }] },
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
              uptime: 50,
              latency_ms: null,
              // All down for 60 days, then all up.
              days: history((i) => ({ checks: 10, up: i < 60 ? 0 : 10, latency_ms: null })),
            },
            { name: "Legacy", status: "paused", uptime: null, latency_ms: null, days: history(() => none) },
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
    expect(portal.querySelector("path")?.getAttribute("d")?.match(/M/g)).toHaveLength(2);
    // All days alike: a flat line through the middle.
    expect(api.querySelector("path")?.getAttribute("d")).toBe("M98.88 16L98.88 16L100 16");
    expect(legacy.querySelector("svg")).toBeNull();
  });
});
