"use client";

import { cn } from "cn";
import { ArrowRightIcon, CircleAlertIcon, CircleCheckIcon, CircleDashedIcon, CircleXIcon, type LucideIcon } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { useSyncExternalStore } from "react";

import type { OverallStatus, PublicStatusPage } from "@/lib/public-status";

import { Notices } from "./notices";
import { pageStyle } from "./styles";

const BANNERS: Record<OverallStatus, { icon: LucideIcon; className: string }> = {
  operational: { icon: CircleCheckIcon, className: "border-success/40 bg-success/10 [&_svg]:text-success" },
  degraded: { icon: CircleAlertIcon, className: "border-warning/40 bg-warning/10 [&_svg]:text-warning" },
  partial_outage: { icon: CircleAlertIcon, className: "border-warning/40 bg-warning/10 [&_svg]:text-warning" },
  major_outage: { icon: CircleXIcon, className: "border-destructive/40 bg-destructive/10 [&_svg]:text-destructive" },
  unknown: { icon: CircleDashedIcon, className: "bg-card [&_svg]:text-muted-foreground" },
};

// Dark or light text on the accent colour, whichever reads better.
function accentForeground(hex: string): string {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255;
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b > 0.4 ? "oklch(0.18 0 0)" : "oklch(0.98 0 0)";
}

const DARK_QUERY = "(prefers-color-scheme: dark)";

function subscribeToSystemTheme(onChange: () => void) {
  const query = window.matchMedia(DARK_QUERY);
  query.addEventListener("change", onChange);
  return () => query.removeEventListener("change", onChange);
}

// The class that gives the page its theme. auto follows the visitor's
// system. The server can't know it, so the server and the hydrating
// browser render none, keeping the app's theme (by default the system's
// too), and the browser sets it right after.
function useThemeClass(theme: PublicStatusPage["theme"]): string | undefined {
  const system = useSyncExternalStore(
    subscribeToSystemTheme,
    () => (window.matchMedia(DARK_QUERY).matches ? "dark" : "light"),
    () => undefined,
  );
  return theme === "auto" ? system : theme;
}

// What every public view of a page shares: its theme and accent colour,
// logo, title and description, and footer. It brings its own theme and
// accent colour, so it looks the same on the public page and in the
// editor's preview, whatever the app's theme. The public pages put their
// language switcher in the toolbar above it.
export function StatusPageFrame({
  page,
  className,
  toolbar,
  children,
}: {
  page: Pick<
    PublicStatusPage,
    | "title"
    | "description"
    | "header_html"
    | "footer_html"
    | "theme"
    | "accent_color"
    | "logo_url"
    | "style"
    | "custom_css_url"
  >;
  className?: string;
  toolbar?: React.ReactNode;
  children: React.ReactNode;
}) {
  const themeClass = useThemeClass(page.theme);
  // The page's accent colour is the theme's --primary, which --sl-accent
  // takes as its default; a custom stylesheet can still override that.
  const accent = page.accent_color
    ? ({
        "--primary": page.accent_color,
        "--primary-foreground": accentForeground(page.accent_color),
      } as React.CSSProperties)
    : undefined;

  // The sl- classes and data- attributes are hooks for custom CSS, a public
  // contract (docs/status-page-css.md): nothing in Statusly styles with
  // them, and changing one is a breaking change.
  return (
    <div
      className={cn("sl-page", themeClass, "status-theme", className)}
      style={accent}
      data-style={page.style}
      data-theme={page.theme}
    >
      {/* The page's own CSS, as a stylesheet of its own and never inline.
          In the body, after the built-in styles in the head, so it wins
          where it is as specific. */}
      {page.custom_css_url && <link rel="stylesheet" href={page.custom_css_url} />}
      <div className="sl-accent-bar h-1 bg-primary" />
      <div className="sl-container mx-auto flex w-full max-w-3xl flex-col gap-8 px-4 py-10 sm:px-6">
        {toolbar && <div className="sl-toolbar -mt-4 flex items-center justify-end gap-3">{toolbar}</div>}
        {/* The page's own header and footer HTML. The backend sanitizes it
            with an allow-list, on save and again when it serves the page;
            the web app puts it in as it is and never sanitizes it itself. */}
        {page.header_html && <div className="sl-custom-header custom-html" dangerouslySetInnerHTML={{ __html: page.header_html }} />}
        <header className="sl-header flex flex-col items-center gap-3 text-center">
          {page.logo_url && (
            // The logo is any size and type the backend accepts (SVG too), so
            // it is shown as it is rather than through next/image.
            // eslint-disable-next-line @next/next/no-img-element
            <img src={page.logo_url} alt="" className="sl-logo h-12 w-auto max-w-60 object-contain" />
          )}
          <h1 className="sl-title font-heading text-2xl font-medium tracking-tight text-balance">{page.title}</h1>
          {page.description && <p className="sl-description max-w-prose whitespace-pre-line text-muted-foreground">{page.description}</p>}
        </header>

        {children}

        {page.footer_html && (
          <footer className="sl-footer border-t pt-6 text-center text-sm text-muted-foreground">
            <div className="sl-custom-footer custom-html" dangerouslySetInnerHTML={{ __html: page.footer_html }} />
          </footer>
        )}
      </div>
    </div>
  );
}

// A status page as visitors see it: the state of the page as a whole, the
// open incidents and the maintenance, and the monitors in the page's
// style. The public page links to the history under the monitors.
export function StatusPageView({
  page,
  className,
  toolbar,
  historyHref,
}: {
  page: PublicStatusPage;
  className?: string;
  toolbar?: React.ReactNode;
  historyHref?: string;
}) {
  const t = useTranslations("PublicStatus");
  const style = pageStyle(page.style);
  const banner = BANNERS[page.status];

  return (
    <StatusPageFrame page={page} className={className} toolbar={toolbar}>
      <div
        role="status"
        className={cn("sl-banner flex items-center gap-3 rounded-lg border p-4 shadow-node", banner.className)}
        data-status={page.status}
      >
        <banner.icon className="sl-banner-icon size-5 shrink-0" aria-hidden />
        <p className="sl-banner-text font-medium">{t(`overall.${page.status}`)}</p>
      </div>

      <Notices page={page} />

      {page.groups.some((g) => g.monitors.length > 0) ? (
        <style.View page={page} />
      ) : (
        <p className="sl-empty text-center text-sm text-muted-foreground">{t("empty")}</p>
      )}

      {historyHref && (
        <Link
          href={historyHref}
          className="sl-history-link inline-flex items-center gap-1.5 self-center text-sm text-muted-foreground underline-offset-4 hover:text-foreground hover:underline"
        >
          {t("historyLink")}
          <ArrowRightIcon className="size-3.5" aria-hidden />
        </Link>
      )}
    </StatusPageFrame>
  );
}
