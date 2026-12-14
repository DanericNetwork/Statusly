import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from "vitest";

import type { MonitorSummary } from "@/lib/monitors";
import { resetCsrfToken } from "@/lib/session";
import type { PageGroup, StatusPage } from "@/lib/status-pages";
import { renderWithProviders } from "@/test/render";

import { StatusPageEditor } from "./editor";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

const PAGE: StatusPage = {
  id: 1,
  slug: "acme",
  title: "Acme Cloud",
  description: "",
  style: "bars",
  accent_color: null,
  theme: "auto",
  show_uptime: true,
  show_response_times: false,
  history_days: 90,
  header_html: "",
  footer_html: "",
  published: false,
  noindex: false,
  password_protected: false,
  custom_css: "",
  allow_external_resources: false,
  logo: null,
  favicon: null,
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-01T10:00:00Z",
};

function summary(id: number, name: string, status: MonitorSummary["status"] = "up"): MonitorSummary {
  return { id, name, status, url: null, status_since: "2026-12-01T10:00:00Z", uptime_24h: 100, uptime_30d: 100, last_check: null, uptime_bar: [] };
}

const MONITORS = [
  summary(1, "Website"),
  summary(2, "Docs"),
  summary(3, "Web app", "down"),
  summary(4, "Public API"),
  summary(5, "Status API"),
];

type Call = { method: string; url: string; body: unknown };

// The backend with one page and the monitors above. PATCH answers the page
// changed, or 422 for the slug "admin"; PUT …/layout answers the layout
// with the monitors' names. The HTML preview stands in for the backend's
// sanitizer by dropping script elements, and tags its answer.
function mockBackend(groups: PageGroup[] = [], page: StatusPage = PAGE) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (url === "/api/monitors/summary") return json(200, { monitors: MONITORS });
      if (url.includes("/stats")) return json(200, { series: [] });
      if (url === "/api/status-pages/1" && method === "GET") return json(200, { status_page: page, groups });
      if (url === "/api/status-pages/1/passwords") return json(200, { passwords: [] });
      if (url === "/api/status-pages/1" && method === "PATCH") {
        if (body.slug === "admin") {
          return json(422, { error: "Check the highlighted fields.", fields: { slug: "This address is reserved. Choose another one." } });
        }
        if (typeof body.custom_css === "string" && body.custom_css.includes("http://")) {
          return json(422, { error: "Check the highlighted fields.", fields: { custom_css: "@import only https:// addresses." } });
        }
        if (typeof body.footer_html === "string" && body.footer_html.includes("too long")) {
          return json(422, { error: "Check the highlighted fields.", fields: { footer_html: "Use at most 16 KB of HTML." } });
        }
        return json(200, { status_page: { ...page, ...body } });
      }
      if (url === "/api/status-pages/html-preview") {
        const clean = (html: string) => html.replace(/<script>.*?<\/script>/g, "").replace(/<p>/g, '<p class="sanitized">');
        return json(200, { header_html: clean(body.header_html), footer_html: clean(body.footer_html) });
      }
      if (url === "/api/status-pages/1/layout") {
        const named = (body.groups as { name: string; monitors: { monitor_id: number; display_name: string | null }[] }[]).map((g) => ({
          name: g.name,
          monitors: g.monitors.map((m) => ({ ...m, monitor_name: MONITORS.find((s) => s.id === m.monitor_id)!.name })),
        }));
        return json(200, { groups: named });
      }
      return json(404, { error: "not found" });
    }),
  );
  return calls;
}

const writes = (calls: Call[]) => calls.filter((c) => c.method !== "GET");

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  toastSuccess.mockClear();
  toastError.mockClear();
});

describe("StatusPageEditor", () => {
  it("shows a monitor's URL on the page once switched on", async () => {
    MONITORS[0].url = "https://example.com";
    onTestFinished(() => void (MONITORS[0].url = null));
    const calls = mockBackend([
      {
        name: "",
        monitors: [
          { monitor_id: 1, display_name: null, show_url: false, monitor_name: "Website" },
          { monitor_id: 2, display_name: null, show_url: false, monitor_name: "Docs" },
        ],
      },
    ]);
    const { user } = renderWithProviders(<StatusPageEditor id="1" />);

    await user.click(await screen.findByRole("tab", { name: "Layout" }));
    // A monitor without a URL has no switch.
    expect(screen.queryByRole("switch", { name: "Show the URL of Docs" })).not.toBeInTheDocument();
    const preview = screen.getByRole("region", { name: "Preview" });
    expect(within(preview).queryByRole("link", { name: "https://example.com" })).not.toBeInTheDocument();

    await user.click(screen.getByRole("switch", { name: "Show the URL of Website" }));
    expect(within(preview).getByRole("link", { name: "https://example.com" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0].body).toEqual({
      groups: [
        {
          name: "",
          monitors: [
            { monitor_id: 1, display_name: null, show_url: true },
            { monitor_id: 2, display_name: null },
          ],
        },
      ],
    });
  });

  it("builds a page of two groups and five monitors, shows it in the preview and saves the layout", async () => {
    const calls = mockBackend();
    const { user } = renderWithProviders(<StatusPageEditor id="1" />);

    expect(await screen.findByRole("link", { name: "Back to status pages" })).toBeInTheDocument();
    // The header and the preview both say the page is a draft.
    expect(screen.getAllByText("Draft", { selector: "[data-slot=badge]" })).toHaveLength(2);
    await user.click(screen.getByRole("tab", { name: "Layout" }));
    await user.click(screen.getByRole("button", { name: "Add group" }));
    await user.type(screen.getByLabelText("Name of group 1"), "Websites");
    await user.click(screen.getByRole("button", { name: "Add group" }));
    await user.type(screen.getByLabelText("Name of group 2"), "APIs");

    const websites = screen.getByRole("listitem", { name: "Websites" });
    await user.click(within(websites).getByRole("button", { name: "Add monitors" }));
    let dialog = await screen.findByRole("dialog", { name: "Add monitors to Websites" });
    for (const name of ["Website", "Docs", "Web app"]) await user.click(within(dialog).getByRole("checkbox", { name }));
    await user.click(within(dialog).getByRole("button", { name: "Add 3 monitors" }));

    const apis = screen.getByRole("listitem", { name: "APIs" });
    await user.click(within(apis).getByRole("button", { name: "Add monitors" }));
    dialog = await screen.findByRole("dialog", { name: "Add monitors to APIs" });
    // Monitors already on the page aren't offered again.
    expect(within(dialog).queryByRole("checkbox", { name: "Website" })).not.toBeInTheDocument();
    await user.click(within(dialog).getByRole("checkbox", { name: "Public API" }));
    await user.click(within(dialog).getByRole("checkbox", { name: "Status API" }));
    await user.click(within(dialog).getByRole("button", { name: "Add 2 monitors" }));

    await user.type(screen.getByLabelText("Display name for Web app"), "Customer portal");

    // The preview renders the unsaved layout, with the display name and the
    // page's state from the monitors' status.
    const preview = screen.getByRole("region", { name: "Preview" });
    expect(within(preview).getByRole("heading", { name: "Websites" })).toBeInTheDocument();
    expect(within(preview).getByRole("heading", { name: "APIs" })).toBeInTheDocument();
    expect(within(preview).getByText("Customer portal")).toBeInTheDocument();
    expect(within(preview).queryByText("Web app")).not.toBeInTheDocument();
    expect(within(preview).getByRole("status")).toHaveTextContent("Some systems are down");

    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(toastSuccess).toHaveBeenCalledWith("Acme Cloud is saved."));
    // Only the layout changed, so only the layout is sent.
    expect(writes(calls)).toEqual([
      {
        method: "PUT",
        url: "/api/status-pages/1/layout",
        body: {
          groups: [
            {
              name: "Websites",
              monitors: [
                { monitor_id: 1, display_name: null },
                { monitor_id: 2, display_name: null },
                { monitor_id: 3, display_name: "Customer portal" },
              ],
            },
            {
              name: "APIs",
              monitors: [
                { monitor_id: 4, display_name: null },
                { monitor_id: 5, display_name: null },
              ],
            },
          ],
        },
      },
    ]);
    expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
  });

  it("removes monitors and groups from the layout", async () => {
    const calls = mockBackend([
      {
        name: "Websites",
        monitors: [
          { monitor_id: 1, display_name: null, monitor_name: "Website" },
          { monitor_id: 2, display_name: "Handbook", monitor_name: "Docs" },
        ],
      },
      { name: "Old", monitors: [{ monitor_id: 3, display_name: null, monitor_name: "Web app" }] },
    ]);
    const { user } = renderWithProviders(<StatusPageEditor id="1" />);

    await user.click(await screen.findByRole("tab", { name: "Layout" }));
    expect(screen.getByLabelText("Display name for Docs")).toHaveValue("Handbook");
    await user.click(screen.getByRole("button", { name: "Remove Website from the page" }));
    await user.click(screen.getByRole("button", { name: "Remove Old" }));
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0].body).toEqual({ groups: [{ name: "Websites", monitors: [{ monitor_id: 2, display_name: "Handbook" }] }] });
  });

  it("saves the settings, publishes the page, and opens the tab of a field the backend refuses", async () => {
    const calls = mockBackend();
    const { user } = renderWithProviders(<StatusPageEditor id="1" />);

    await screen.findByRole("link", { name: "Back to status pages" });
    await user.click(screen.getByRole("switch", { name: /Published/ }));
    await user.clear(screen.getByLabelText("Address"));
    await user.type(screen.getByLabelText("Address"), "admin");
    await user.click(screen.getByRole("tab", { name: "Appearance" }));
    await user.click(screen.getByRole("radio", { name: /^Cards/ }));
    await user.click(screen.getByRole("radio", { name: "Dark" }));
    await user.type(screen.getByLabelText("Accent colour"), "#6D28D9");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("This address is reserved. Choose another one.")).toBeVisible();
    expect(screen.getByRole("tab", { name: /General/ })).toHaveAttribute("data-state", "active");
    expect(toastSuccess).not.toHaveBeenCalled();

    await user.clear(screen.getByLabelText("Address"));
    await user.type(screen.getByLabelText("Address"), "acme-cloud");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(toastSuccess).toHaveBeenCalledWith("Acme Cloud is saved."));
    expect(writes(calls)[1]).toMatchObject({
      method: "PATCH",
      url: "/api/status-pages/1",
      body: { slug: "acme-cloud", published: true, style: "cards", theme: "dark", accent_color: "#6d28d9" },
    });
    // The header follows the stored page.
    expect(screen.getByText("Published", { selector: "[data-slot=badge]" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open public page" })).toHaveAttribute("href", "/status/acme-cloud");
  });

  it("applies the custom CSS in the preview only, and saves the external resources option", async () => {
    const css = ".sl-page { --sl-accent: #e11d48; }";
    const calls = mockBackend([], { ...PAGE, custom_css: css });
    const { user } = renderWithProviders(<StatusPageEditor id="1" />);

    const preview = await screen.findByRole("region", { name: "Preview" });
    const style = await waitFor(() => {
      const el = preview.querySelector("style");
      expect(el).not.toBeNull();
      return el!;
    });
    // Scoped to the preview, so it can't restyle the editor around it.
    expect(style.textContent).toMatch(/^@scope \(\[data-sl-preview\]\) \{/);
    expect(style.textContent).toContain("--sl-accent: #e11d48");
    expect(preview.querySelector("link[rel=stylesheet]")).toBeNull();

    await user.click(screen.getByRole("tab", { name: "Custom CSS" }));
    expect(screen.getByRole("link", { name: /Classes and variables you can use/ })).toHaveAttribute(
      "href",
      expect.stringContaining("docs/status-page-css.md"),
    );
    await user.click(screen.getByRole("switch", { name: /Allow external images and fonts/ }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(toastSuccess).toHaveBeenCalledWith("Acme Cloud is saved."));
    expect(writes(calls)[0]).toMatchObject({ method: "PATCH", body: { custom_css: css, allow_external_resources: true } });
  });

  it("shows the header and footer HTML in the preview as the backend sanitizes it", async () => {
    const calls = mockBackend([], { ...PAGE, header_html: "<p>Main site</p><script>alert(1)</script>", footer_html: "<p>Support</p>" });
    const { user } = renderWithProviders(<StatusPageEditor id="1" />);

    const preview = await screen.findByRole("region", { name: "Preview" });
    await waitFor(() => expect(preview.querySelector(".sl-custom-header p.sanitized")).toHaveTextContent("Main site"));
    expect(preview.querySelector(".sl-custom-header")!.innerHTML).not.toContain("script");
    expect(preview.querySelector(".sl-footer .sl-custom-footer p.sanitized")).toHaveTextContent("Support");
    expect(calls.filter((c) => c.url === "/api/status-pages/html-preview")).toEqual([
      {
        method: "POST",
        url: "/api/status-pages/html-preview",
        body: { header_html: "<p>Main site</p><script>alert(1)</script>", footer_html: "<p>Support</p>" },
      },
    ]);

    await user.click(screen.getByRole("tab", { name: "Custom HTML" }));
    expect(screen.getByText(/Allowed: a, p, br/)).toBeVisible();
    expect(screen.getByText("Header HTML")).toBeVisible();
    expect(screen.getByText("Footer HTML")).toBeVisible();
  });

  it("asks nothing of the backend for a page without header and footer HTML", async () => {
    const calls = mockBackend();
    renderWithProviders(<StatusPageEditor id="1" />);

    const preview = await screen.findByRole("region", { name: "Preview" });
    await waitFor(() => expect(preview.querySelector(".sl-title")).toHaveTextContent("Acme Cloud"));
    expect(preview.querySelector(".sl-custom-header, .sl-footer")).toBeNull();
    expect(calls.some((c) => c.url === "/api/status-pages/html-preview")).toBe(false);
  });

  it("opens the HTML tab when the backend refuses the HTML", async () => {
    mockBackend([], { ...PAGE, footer_html: "<p>too long</p>" });
    const { user } = renderWithProviders(<StatusPageEditor id="1" />);

    await screen.findByRole("link", { name: "Back to status pages" });
    await user.click(screen.getByRole("switch", { name: /Published/ }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Use at most 16 KB of HTML.")).toBeVisible();
    expect(screen.getByRole("tab", { name: /HTML/ })).toHaveAttribute("data-state", "active");
  });

  it("opens the Custom CSS tab when the backend refuses the CSS", async () => {
    mockBackend([], { ...PAGE, custom_css: '@import "http://fonts.example/a.css";' });
    const { user } = renderWithProviders(<StatusPageEditor id="1" />);

    await screen.findByRole("link", { name: "Back to status pages" });
    // The form checks the CSS too: a save that changes something else is
    // refused before it reaches the backend.
    await user.click(screen.getByRole("switch", { name: /Published/ }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("@import only https:// addresses.")).toBeVisible();
    expect(screen.getByRole("tab", { name: /Custom CSS/ })).toHaveAttribute("data-state", "active");
  });

  it("switches password protection on with the other settings, and warns while the page has no password", async () => {
    const calls = mockBackend();
    const { user } = renderWithProviders(<StatusPageEditor id="1" />);

    await user.click(await screen.findByRole("tab", { name: "Access" }));
    expect(await screen.findByText("No passwords yet.")).toBeInTheDocument();
    expect(screen.queryByText("Nobody can open this page until you add a password.")).not.toBeInTheDocument();

    await user.click(screen.getByRole("switch", { name: /Password protection/ }));
    // Only once saved.
    expect(screen.queryByText("Nobody can open this page until you add a password.")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0]).toMatchObject({ method: "PATCH", url: "/api/status-pages/1", body: { password_protected: true } });
    expect(await screen.findByText("Nobody can open this page until you add a password.")).toBeVisible();
  });

  it("shows a missing page as not found", async () => {
    mockBackend();
    renderWithProviders(<StatusPageEditor id="abc" />);
    expect(await screen.findByText("This status page doesn't exist.")).toBeInTheDocument();
  });
});
