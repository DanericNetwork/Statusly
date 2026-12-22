import { act, fireEvent, screen, within } from "@testing-library/react";
import { NextIntlClientProvider } from "next-intl";
import { renderToString } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { TooltipProvider } from "@/components/ui/tooltip";
import { TIME_ZONE } from "@/i18n/config";
import type { PublicDay, PublishedStatusPage } from "@/lib/public-status";
import en from "@/messages/en.json";
import { renderWithProviders } from "@/test/render";

import { PublicStatus } from "./public-status";

const router = { refresh: vi.fn() };
vi.mock("next/navigation", () => ({ useRouter: () => router }));

// 30 days ending 2026-12-11, with checks on the last two: all up, then one
// down of four and 1h 23m of down time, during an incident.
function days(): PublicDay[] {
  return Array.from({ length: 30 }, (_, i) => ({
    at: new Date(Date.UTC(2026, 10, 12 + i)).toISOString(),
    checks: i === 28 ? 2 : i === 29 ? 4 : 0,
    up: i === 28 ? 2 : i === 29 ? 3 : 0,
    down_seconds: i === 29 ? 4980 : 0,
    latency_ms: null,
    incidents: i === 29 ? [{ title: "Slow logins", impact: "minor" as const }] : [],
  }));
}

const PAGE: PublishedStatusPage = {
  title: "Acme Cloud",
  description: "Our services.",
  header_html: '<a href="https://example.com" rel="nofollow noopener" target="_blank">Main site</a>',
  footer_html: "<p>Questions? Mail us.</p>",
  style: "bars",
  theme: "auto",
  accent_color: "#2563eb",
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
  groups: [
    {
      name: "Websites",
      monitors: [
        { name: "Customer portal", status: "up", url: null, incident_impact: null, uptime: 83.333, latency_ms: null, days: days() },
        {
          name: "Docs",
          status: "up",
          url: null, incident_impact: null,
          uptime: null,
          latency_ms: null,
          days: days().map((d) => ({ ...d, checks: 0, up: 0, incidents: [] })),
        },
      ],
    },
  ],
};

const FETCHED_AT = "2026-12-11T09:00:00Z";

// The mock it returns sees only the public requests. The signed-in list that
// the edit link reads has its own answer, a visitor's by default.
function mockBackend(answer: () => Response, list: () => Response = () => json(401, {})) {
  const fetchMock = vi.fn(async (_url: string, _init: RequestInit) => answer());
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => (url === "/api/status-pages" ? list() : fetchMock(url, init)));
  return fetchMock;
}

const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status });

beforeEach(() => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  router.refresh.mockReset();
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

async function tick(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

describe("PublicStatus", () => {
  it("loads the page's custom CSS as a stylesheet of its own, never inline", () => {
    const url = "/api/public/status/acme/custom.css?v=0123456789abcdef";
    const html = renderToString(
      <NextIntlClientProvider locale="en" messages={en} timeZone={TIME_ZONE}>
        <TooltipProvider>
          <PublicStatus slug="acme" initial={{ ...PAGE, custom_css_url: url }} fetchedAt={FETCHED_AT} />
        </TooltipProvider>
      </NextIntlClientProvider>,
    );
    expect(html).toContain(`<link rel="stylesheet" href="${url}"/>`);
    expect(html).not.toContain("<style");
    // Without custom CSS, no link.
    const plain = renderToString(
      <NextIntlClientProvider locale="en" messages={en} timeZone={TIME_ZONE}>
        <TooltipProvider>
          <PublicStatus slug="acme" initial={PAGE} fetchedAt={FETCHED_AT} />
        </TooltipProvider>
      </NextIntlClientProvider>,
    );
    expect(plain).not.toContain("custom.css");
  });

  it("shows the page's state, groups and monitors with their uptime", () => {
    mockBackend(() => json(200, { status_page: PAGE }));
    renderWithProviders(<PublicStatus slug="acme" initial={PAGE} fetchedAt={FETCHED_AT} />);

    expect(screen.getByRole("main")).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 1, name: "Acme Cloud" })).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("All systems operational");
    expect(screen.getByRole("heading", { level: 2, name: "Websites" })).toBeInTheDocument();
    expect(screen.getByText("83.33% uptime")).toBeInTheDocument();
    expect(screen.getByRole("img", { name: "Uptime in the last 30 days: 83.33%" })).toBeInTheDocument();
    expect(screen.getByRole("img", { name: "No checks in the last 30 days" })).toBeInTheDocument();
    expect(screen.getByText("Questions? Mail us.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Language" })).toBeInTheDocument();
    expect(screen.getByText(/^Updated /)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Past incidents and maintenance" })).toHaveAttribute("href", "/status/acme/history");
  });

  it("links to the editor when signed in", async () => {
    mockBackend(
      () => json(200, { status_page: PAGE }),
      () => json(200, { status_pages: [{ id: 7, slug: "acme" }] }),
    );
    renderWithProviders(<PublicStatus slug="acme" initial={PAGE} fetchedAt={FETCHED_AT} />);
    expect(await screen.findByRole("link", { name: "Edit status page" })).toHaveAttribute("href", "/status-pages/7");
  });

  it("shows a day's down time, checks and incidents while pointing at it", () => {
    mockBackend(() => json(200, { status_page: PAGE }));
    renderWithProviders(<PublicStatus slug="acme" initial={PAGE} fetchedAt={FETCHED_AT} />);

    const bar = screen.getByRole("img", { name: "Uptime in the last 30 days: 83.33%" });
    // 300 px wide: 10 px per day, so x = 295 is the last day.
    vi.spyOn(bar, "getBoundingClientRect").mockReturnValue({ left: 0, width: 300, top: 0, height: 32 } as DOMRect);
    fireEvent.pointerMove(bar, { clientX: 295, pointerType: "mouse" });
    expect(screen.getByText("Dec 11, 2026")).toBeInTheDocument();
    expect(screen.getByText("Down for 1h 23m")).toBeInTheDocument();
    expect(screen.getByText("3 of 4 checks up")).toBeInTheDocument();
    expect(screen.getByText("Slow logins")).toBeInTheDocument();

    fireEvent.pointerMove(bar, { clientX: 285, pointerType: "mouse" });
    expect(screen.getByText("No downtime")).toBeInTheDocument();
    expect(screen.getByText("2 of 2 checks up")).toBeInTheDocument();

    // A day without checks says only that.
    fireEvent.pointerMove(bar, { clientX: 5, pointerType: "mouse" });
    expect(screen.getByText("Nov 12, 2026")).toBeInTheDocument();
    expect(screen.getByText("No checks")).toBeInTheDocument();
    expect(screen.queryByText("No downtime")).not.toBeInTheDocument();
    expect(screen.queryByText("Slow logins")).not.toBeInTheDocument();

    fireEvent.pointerLeave(bar, { pointerType: "mouse" });
    expect(screen.queryByText("Nov 12, 2026")).not.toBeInTheDocument();
  });

  it("refreshes every 30 seconds, and not while the tab is hidden", async () => {
    const down: PublishedStatusPage = {
      ...PAGE,
      status: "partial_outage",
      groups: [{ ...PAGE.groups[0], monitors: [{ ...PAGE.groups[0].monitors[0], status: "down" }, PAGE.groups[0].monitors[1]] }],
    };
    const fetchMock = mockBackend(() => json(200, { status_page: down }));
    renderWithProviders(<PublicStatus slug="acme" initial={PAGE} fetchedAt={FETCHED_AT} />);

    await tick(29_000);
    expect(fetchMock).not.toHaveBeenCalled();
    await tick(1_000);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock.mock.calls[0]).toEqual(["/api/public/status/acme", expect.objectContaining({ method: "GET" })]);
    expect(screen.getByRole("status")).toHaveTextContent("Some systems are down");
    const portal = screen.getByText("Customer portal").closest("li")!;
    expect(within(portal).getByRole("img", { name: "Down" })).toBeInTheDocument();

    Object.defineProperty(document, "hidden", { configurable: true, get: () => true });
    try {
      await tick(60_000);
      expect(fetchMock).toHaveBeenCalledTimes(1);
      Object.defineProperty(document, "hidden", { configurable: true, get: () => false });
      // Shown again after a while: it catches up at once.
      await act(async () => {
        document.dispatchEvent(new Event("visibilitychange"));
      });
      expect(fetchMock).toHaveBeenCalledTimes(2);
    } finally {
      // Back to jsdom's own document.hidden.
      Reflect.deleteProperty(document, "hidden");
    }
  });

  it("keeps the page on a failed refresh, and renders it again once taken down", async () => {
    let answer = json(503, { error: "The database can't be reached. Try again." });
    mockBackend(() => answer);
    renderWithProviders(<PublicStatus slug="acme" initial={PAGE} fetchedAt={FETCHED_AT} />);

    await tick(30_000);
    expect(screen.getByRole("status")).toHaveTextContent("All systems operational");
    expect(router.refresh).not.toHaveBeenCalled();

    answer = json(404, { error: "This status page doesn't exist." });
    await tick(30_000);
    expect(router.refresh).toHaveBeenCalledTimes(1);
  });

  it("renders the page again once it needs a password", async () => {
    mockBackend(() =>
      json(401, {
        error: "This status page needs a password.",
        code: "password_required",
        status_page: { title: "Acme Cloud", theme: "auto", accent_color: null, logo_url: null, favicon_url: null },
      }),
    );
    renderWithProviders(<PublicStatus slug="acme" initial={PAGE} fetchedAt={FETCHED_AT} />);

    await tick(30_000);
    expect(router.refresh).toHaveBeenCalledTimes(1);
  });
});
