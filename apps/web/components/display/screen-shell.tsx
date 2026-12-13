"use client";

import { cn } from "cn";
import { CircleAlertIcon, CircleCheckIcon, CircleHelpIcon, TriangleAlertIcon, WifiOffIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";
import { useSyncExternalStore, type ReactNode } from "react";

import { useDuration } from "@/hooks/use-duration";
import { dimmed, pixelShift } from "@/lib/burn-in";
import type { OverallStatus } from "@/lib/public-status";
import { isStale } from "@/lib/screen-layout";
import type { AnyScreen } from "@/lib/screens";

// What every template has around its body: the overall status banner with
// the display's name and a clock, the time of the last update, and the
// stale marker. Templates (overview, server wall, incident focus) render
// only their body inside it.
//
// The screen scales with its size: its font size follows the shorter side
// of the window and everything inside is sized in em, so a 4K screen shows
// what a 1080p one does, twice as big. Nothing scrolls.

// Clocks by interval, shared by every component that ticks as often. A
// clock's timer runs only while something listens to it.
const clocks = new Map<number, { now: number; subscribe: (listener: () => void) => () => void }>();

function clock(every: number) {
  let found = clocks.get(every);
  if (found) return found;
  const listeners = new Set<() => void>();
  let timer: number | undefined;
  const c = {
    now: Date.now(),
    subscribe(listener: () => void) {
      listeners.add(listener);
      if (listeners.size === 1) {
        c.now = Date.now();
        timer = window.setInterval(() => {
          c.now = Date.now();
          for (const l of listeners) l();
        }, every);
      }
      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) window.clearInterval(timer);
      };
    },
  };
  found = c;
  clocks.set(every, c);
  return c;
}

const noTime = () => null;

// The current time (ms), every `every` ms; null on the server and while
// hydrating, so the two agree.
export function useNow(every: number): number | null {
  const c = clock(every);
  return useSyncExternalStore(c.subscribe, () => c.now, noTime);
}

export const BANNER: Record<OverallStatus, { tone: string; Icon: typeof CircleCheckIcon }> = {
  operational: { tone: "border-success bg-success/15 text-success", Icon: CircleCheckIcon },
  degraded: { tone: "border-warning bg-warning/15 text-warning", Icon: TriangleAlertIcon },
  partial_outage: { tone: "border-destructive bg-destructive/15 text-destructive", Icon: CircleAlertIcon },
  major_outage: { tone: "border-destructive bg-destructive/25 text-destructive", Icon: CircleAlertIcon },
  unknown: { tone: "border-muted-foreground/50 bg-muted text-muted-foreground", Icon: CircleHelpIcon },
};

export function ScreenShell({
  screen,
  live,
  checkedAt,
  bare = false,
  note,
  children,
}: {
  screen: AnyScreen;
  live: boolean;
  checkedAt: number;
  // In the footer, such as where a rotation is.
  note?: ReactNode;
  // Without the banner, for a template that shows the status and the clock
  // itself.
  bare?: boolean;
  children: ReactNode;
}) {
  const overall = useTranslations("PublicStatus.overall");
  // A few seconds late is fine for the stale mark; the clock ticks apart.
  const now = useNow(5_000);
  const stale = now !== null && isStale(checkedAt, now);
  const lowPower = screen.display.low_power;
  const { tone, Icon } = BANNER[screen.status] ?? BANNER.unknown;
  // Burn-in protection (lib/burn-in.ts) follows the same 5-second clock: a
  // shift step or the start of the dim hours shows within seconds, and a
  // new problem brightens the screen on the render that brings it.
  const shift = now !== null && screen.display.pixel_shift ? pixelShift(now) : null;
  const dim = now !== null && dimmed(screen, now, stale);

  return (
    <div
      className="screen relative h-svh w-full overflow-hidden"
      data-stale={stale || undefined}
      data-low-power={lowPower || undefined}
      data-dimmed={dim || undefined}
    >
      {/* What pixel shift moves: a transform only, so no layout work. The
          root clips the few pixels that move out of it. */}
      <div
        className="screen-frame relative flex h-full w-full flex-col"
        data-testid="screen-frame"
        style={shift ? { transform: `translate(${shift.x}px, ${shift.y}px)` } : undefined}
      >
        {!bare && (
          <header className={cn("flex items-center gap-[0.8em] border-b-[0.25em] px-[1.2em] py-[0.6em]", tone)} data-overall={screen.status}>
            <Icon className="size-[2.4em] shrink-0" aria-hidden />
            <div className="flex min-w-0 flex-1 flex-col">
              <p className="truncate text-[2.2em] leading-tight font-semibold">{overall(screen.status)}</p>
              <h1 className="truncate text-[1.1em] text-foreground/80">{screen.display.name}</h1>
            </div>
            <Clock />
          </header>
        )}

        <main className="screen-body flex min-h-0 flex-1 flex-col">{children}</main>

        <Footer live={live} checkedAt={checkedAt} lowPower={lowPower} note={note} />
        {stale && now !== null && <StaleMarker checkedAt={checkedAt} now={now} />}
      </div>
      {/* Over everything, the edges pixel shift uncovers too. */}
      {dim && <div className="screen-dim pointer-events-none absolute inset-0" data-testid="screen-dim" aria-hidden />}
    </div>
  );
}

// The time and date, big enough to read across the room.
function Clock() {
  const format = useFormatter();
  const now = useNow(1_000);
  if (now === null) return <div className="w-[6em]" />;
  const at = new Date(now);
  return (
    <div className="flex shrink-0 flex-col items-end text-foreground">
      <time className="text-[2.4em] leading-none font-semibold tabular-nums" dateTime={at.toISOString()}>
        {format.dateTime(at, { hour: "2-digit", minute: "2-digit" })}
      </time>
      <span className="text-[0.95em] text-muted-foreground">{format.dateTime(at, { weekday: "long", day: "numeric", month: "long" })}</span>
    </div>
  );
}

function Footer({ live, checkedAt, lowPower, note }: { live: boolean; checkedAt: number; lowPower: boolean; note?: ReactNode }) {
  const t = useTranslations("Screen");
  const format = useFormatter();
  return (
    <footer className="flex items-center justify-between gap-[1em] px-[1.2em] py-[0.4em] text-[0.9em] text-muted-foreground">
      <span className="tabular-nums" data-testid="last-updated">
        {t("lastUpdated", { time: format.dateTime(new Date(checkedAt), { hour: "2-digit", minute: "2-digit", second: "2-digit" }) })}
      </span>
      {note}
      <span className="flex items-center gap-[0.5em]">
        <span
          className={cn("size-[0.6em] rounded-full", live ? "bg-success" : "bg-warning")}
          role="img"
          aria-label={live ? t("live") : t("reconnecting")}
        />
        {lowPower ? t("lowPower") : live ? t("live") : t("reconnecting")}
      </span>
    </footer>
  );
}

// Over the body when the data is older than it should be: the screen may
// show what is no longer true, and says so plainly rather than freezing.
function StaleMarker({ checkedAt, now }: { checkedAt: number; now: number }) {
  const t = useTranslations("Screen");
  const duration = useDuration();
  return (
    <div
      role="alert"
      className="absolute inset-x-0 bottom-[2.2em] flex items-center justify-center gap-[0.6em] bg-warning px-[1em] py-[0.6em] text-[1.6em] font-semibold text-black"
    >
      <WifiOffIcon className="size-[1.2em] shrink-0" aria-hidden />
      {t("stale", { age: duration(now - checkedAt) })}
    </div>
  );
}
