"use client";

import { cn } from "cn";
import { LinkIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import type { ComponentType } from "react";

import { useScreen, type ScreenOptions } from "@/hooks/use-screen";
import type { DisplayTemplate } from "@/lib/displays";
import { problemsOf } from "@/lib/incident-focus";
import { isPrivate, type AnyScreen, type ScreenSource } from "@/lib/screens";
import { wallStatus } from "@/lib/server-wall";

import { IncidentFocus } from "./incident-focus";
import { Overview } from "./overview";
import { ServerWall } from "./server-wall";
import { ScreenShell } from "./screen-shell";

// What a template renders inside the shell.
export type TemplateProps = {
  screen: AnyScreen;
  latencies: ReadonlyMap<number, readonly number[]>;
  // Each server's recent CPU use, by key.
  cpuHistory: ReadonlyMap<number, readonly number[]>;
};

// The body of each template.
const TEMPLATES: Record<DisplayTemplate, ComponentType<TemplateProps>> = {
  overview: Overview,
  server_wall: ServerWall,
  incident_focus: IncidentFocus,
};

// A wall display as a screen shows it, full screen and kept current by
// its stream, for weeks on end: the shell (status banner, clock, last
// update, stale marker) around the display's template.
export function DisplayScreen({ source, initial, options }: { source: ScreenSource; initial: AnyScreen; options?: ScreenOptions }) {
  const { screen, gone, live, checkedAt, latencies, cpuHistory } = useScreen(source, initial, options);
  const theme = screen.display.theme;
  // A server wall shows internal metrics, so a public display has none to
  // show and gets the overview.
  const wall = screen.display.template === "server_wall" && isPrivate(screen) ? screen : null;
  const Template =
    screen.display.template === "server_wall" && !wall ? Overview : (TEMPLATES[screen.display.template as DisplayTemplate] ?? Overview);

  // While all is well, incident focus is one calm screen with its own
  // status and clock.
  const calm = screen.display.template === "incident_focus" && problemsOf(screen).length === 0;

  return (
    <div className={cn(theme, "screen-root bg-background text-foreground")} data-theme={theme}>
      {gone ? (
        <Gone />
      ) : (
        <ScreenShell screen={wall ? { ...wall, status: wallStatus(wall) } : screen} live={live} checkedAt={checkedAt} bare={calm}>
          <Template screen={screen} latencies={latencies} cpuHistory={cpuHistory} />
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
