"use client";

import { cn } from "cn";
import { CircleAlertIcon, CircleCheckIcon, CircleDashedIcon, CircleXIcon, type LucideIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useSyncExternalStore } from "react";

import type { OverallStatus, PublicStatusPage } from "@/lib/public-status";

import { pageStyle } from "./styles";

const BANNERS: Record<OverallStatus, { icon: LucideIcon; className: string }> = {
  operational: { icon: CircleCheckIcon, className: "border-success/40 bg-success/10 [&_svg]:text-success" },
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

// A status page as visitors see it: logo, title and description, the
// state of the page as a whole, the monitors in the page's style, and the
// footer. It brings its own theme and accent colour, so it looks the same
// on the public page and in the editor's preview, whatever the app's theme.
// The public page puts its language switcher in the toolbar above it.
export function StatusPageView({
  page,
  className,
  toolbar,
}: {
  page: PublicStatusPage;
  className?: string;
  toolbar?: React.ReactNode;
}) {
  const t = useTranslations("PublicStatus");
  const themeClass = useThemeClass(page.theme);
  const style = pageStyle(page.style);
  const banner = BANNERS[page.status];
  const accent = page.accent_color
    ? ({
        "--primary": page.accent_color,
        "--primary-foreground": accentForeground(page.accent_color),
        "--ring": page.accent_color,
      } as React.CSSProperties)
    : undefined;

  return (
    <div className={cn(themeClass, "bg-background text-foreground", className)} style={accent}>
      <div className="h-1 bg-primary" />
      <div className="mx-auto flex w-full max-w-3xl flex-col gap-8 px-4 py-10 sm:px-6">
        {toolbar && <div className="-mt-4 flex items-center justify-end gap-3">{toolbar}</div>}
        <header className="flex flex-col items-center gap-3 text-center">
          {page.logo_url && (
            // The logo is any size and type the backend accepts (SVG too), so
            // it is shown as it is rather than through next/image.
            // eslint-disable-next-line @next/next/no-img-element
            <img src={page.logo_url} alt="" className="h-12 w-auto max-w-60 object-contain" />
          )}
          <h1 className="font-heading text-2xl font-medium tracking-tight text-balance">{page.title}</h1>
          {page.description && <p className="max-w-prose whitespace-pre-line text-muted-foreground">{page.description}</p>}
        </header>

        <div role="status" className={cn("flex items-center gap-3 border p-4 shadow-node", banner.className)}>
          <banner.icon className="size-5 shrink-0" aria-hidden />
          <p className="font-medium">{t(`overall.${page.status}`)}</p>
        </div>

        {page.groups.some((g) => g.monitors.length > 0) ? (
          <style.View page={page} />
        ) : (
          <p className="text-center text-sm text-muted-foreground">{t("empty")}</p>
        )}

        {page.footer_text && (
          <footer className="border-t pt-6 text-center text-sm whitespace-pre-line text-muted-foreground">{page.footer_text}</footer>
        )}
      </div>
    </div>
  );
}
