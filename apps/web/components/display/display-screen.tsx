"use client";

import { cn } from "cn";
import { LinkIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import type { ComponentType, ReactNode } from "react";

import { useScreen, type ScreenOptions } from "@/hooks/use-screen";
import type { DisplayTemplate } from "@/lib/displays";
import { problemsOf } from "@/lib/incident-focus";
import { isPrivate, type AnyScreen, type ScreenSource } from "@/lib/screens";
import { wallStatus } from "@/lib/server-wall";

import { IncidentFocus } from "./incident-focus";
import { Overview } from "./overview";
import { ScreenAlert } from "./screen-alert";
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
  return gone ? (
    <ScreenRoot theme={screen.display.theme}>
      <Gone />
    </ScreenRoot>
  ) : (
    <ScreenRoot theme={screen.display.theme}>
      <DisplayView screen={screen} live={live} checkedAt={checkedAt} latencies={latencies} cpuHistory={cpuHistory} />
      <ScreenAlert screens={[screen]} memory={`display.${screen.display.slug}`} />
    </ScreenRoot>
  );
}

// The root of a screen, in its theme.
export function ScreenRoot({ theme, children }: { theme: string; children: ReactNode }) {
  return (
    <div className={cn(theme, "screen-root bg-background text-foreground")} data-theme={theme}>
      {children}
    </div>
  );
}

// One display's data in its shell, as a display's own screen or a
// rotation shows it. note goes in the footer.
export function DisplayView({
  screen,
  live,
  checkedAt,
  latencies,
  cpuHistory,
  note,
}: TemplateProps & { live: boolean; checkedAt: number; note?: ReactNode }) {
  // A server wall shows internal metrics, so a public display has none to
  // show and gets the overview.
  const wall = screen.display.template === "server_wall" && isPrivate(screen) ? screen : null;
  const Template =
    screen.display.template === "server_wall" && !wall ? Overview : (TEMPLATES[screen.display.template as DisplayTemplate] ?? Overview);

  // While all is well, incident focus is one calm screen with its own
  // status and clock.
  const calm = screen.display.template === "incident_focus" && problemsOf(screen).length === 0;

  return (
    <ScreenShell screen={wall ? { ...wall, status: wallStatus(wall) } : screen} live={live} checkedAt={checkedAt} bare={calm} note={note}>
      <Template screen={screen} latencies={latencies} cpuHistory={cpuHistory} />
    </ScreenShell>
  );
}

// The display or the link is gone. There is nothing to sign in to: the
// screen needs a new link from an admin.
export function Gone() {
  const t = useTranslations("Screen");
  return <ScreenMessage title={t("goneTitle")} description={t("goneDescription")} />;
}

// A message that fills the screen, in place of a display.
export function ScreenMessage({ title, description, Icon = LinkIcon }: { title: string; description: string; Icon?: typeof LinkIcon }) {
  return (
    <main className="flex h-svh flex-col items-center justify-center gap-[0.6em] p-[2em] text-center">
      <Icon className="size-[3em] text-muted-foreground" aria-hidden />
      <h1 className="text-[2em] font-semibold">{title}</h1>
      <p className="max-w-[30em] text-[1.1em] text-muted-foreground">{description}</p>
    </main>
  );
}
