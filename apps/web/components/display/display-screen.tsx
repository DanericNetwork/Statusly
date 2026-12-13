"use client";

import { cn } from "cn";
import { LinkIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import type { ComponentType } from "react";

import { useScreen, type ScreenOptions } from "@/hooks/use-screen";
import type { DisplayTemplate } from "@/lib/displays";
import type { AnyScreen, ScreenSource } from "@/lib/screens";

import { Overview } from "./overview";
import { ScreenShell } from "./screen-shell";

// What a template renders inside the shell.
export type TemplateProps = { screen: AnyScreen; latencies: ReadonlyMap<number, readonly number[]> };

// The body of each template. Server wall and incident focus show the
// overview until they have their own.
const TEMPLATES: Record<DisplayTemplate, ComponentType<TemplateProps>> = {
  overview: Overview,
  server_wall: Overview,
  incident_focus: Overview,
};

// A wall display as a screen shows it, full screen and kept current by
// its stream, for weeks on end: the shell (status banner, clock, last
// update, stale marker) around the display's template.
export function DisplayScreen({ source, initial, options }: { source: ScreenSource; initial: AnyScreen; options?: ScreenOptions }) {
  const { screen, gone, live, checkedAt, latencies } = useScreen(source, initial, options);
  const theme = screen.display.theme;
  const Template = TEMPLATES[screen.display.template as DisplayTemplate] ?? Overview;

  return (
    <div className={cn(theme, "screen-root bg-background text-foreground")} data-theme={theme}>
      {gone ? (
        <Gone />
      ) : (
        <ScreenShell screen={screen} live={live} checkedAt={checkedAt}>
          <Template screen={screen} latencies={latencies} />
        </ScreenShell>
      )}
    </div>
  );
}

// The display or the link is gone. There is nothing to sign in to: the
// screen needs a new link from an admin.
function Gone() {
  const t = useTranslations("Screen");
  return (
    <main className="flex h-svh flex-col items-center justify-center gap-[0.6em] p-[2em] text-center">
      <LinkIcon className="size-[3em] text-muted-foreground" aria-hidden />
      <h1 className="text-[2em] font-semibold">{t("goneTitle")}</h1>
      <p className="max-w-[30em] text-[1.1em] text-muted-foreground">{t("goneDescription")}</p>
    </main>
  );
}
