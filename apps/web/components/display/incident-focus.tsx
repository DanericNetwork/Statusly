"use client";

import { cn } from "cn";
import { TriangleAlertIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";

import { IncidentMarkdown } from "@/components/incidents/markdown";
import { IMPACT_TONES } from "@/components/public-status/impact";
import { useDuration } from "@/hooks/use-duration";
import { MASTER } from "@/lib/agents";
import { problemsOf, type Problem } from "@/lib/incident-focus";
import { fitGrid } from "@/lib/screen-layout";
import { maintenanceActive, type AnyScreen, type PrivateScreenMonitor, type ScreenIncident, type ScreenMaintenance } from "@/lib/screens";

import type { TemplateProps } from "./display-screen";
import { affects, MaintenanceNotice, More } from "./overview";
import { BANNER, useNow } from "./screen-shell";
import { useSize } from "./use-size";

// What fits on screen; the rest is counted.
const MAX_CARDS = 6;
const MAX_MAINTENANCE = 3;
const MAX_FAILING = 3;
// A card's width to height.
const CARD_ASPECT = 1.5;

// Incident focus: a calm screen while all is well, and large cards for the
// open incidents and the down or degraded monitors while it isn't.
export function IncidentFocus({ screen }: TemplateProps) {
  const now = useNow(10_000);
  const problems = problemsOf(screen);
  const names = new Map(screen.groups.flatMap((g) => g.monitors.map((m) => [m.key, m.name] as const)));
  const maintenance = screen.maintenance.map((m) => ({ m, active: now === null ? m.active : maintenanceActive(m, now) }));
  // What has ended since the last read is left out.
  const current = maintenance.filter(({ m, active }) => active || now === null || Date.parse(m.starts_at) > now);

  if (problems.length === 0) {
    return <Calm screen={screen} maintenance={current} names={names} />;
  }
  return (
    <div className="flex min-h-0 flex-1 flex-col gap-[0.8em] p-[1em]">
      <Cards problems={problems} names={names} now={now} />
      <Maintenance items={current.filter((i) => i.active)} names={names} />
    </div>
  );
}

type Item = { m: ScreenMaintenance; active: boolean };

function Calm({ screen, maintenance, names }: { screen: AnyScreen; maintenance: Item[]; names: Map<number, string> }) {
  const t = useTranslations("Screen");
  const overall = useTranslations("PublicStatus.overall");
  const format = useFormatter();
  const now = useNow(1_000);
  const { Icon } = BANNER[screen.status] ?? BANNER.unknown;
  const at = now === null ? null : new Date(now);
  return (
    <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-[1.6em] p-[1.5em] text-center" data-calm>
      <div className="flex flex-col items-center gap-[0.6em]" data-overall={screen.status}>
        <Icon className={cn("size-[7em]", screen.status === "operational" ? "text-success" : "text-muted-foreground")} aria-hidden />
        <p className="text-[3.4em] leading-tight font-semibold text-balance">{overall(screen.status)}</p>
        <h1 className="text-[1.3em] text-muted-foreground">{screen.display.name}</h1>
        {names.size === 0 && <p className="text-[1.3em] text-muted-foreground">{t("empty")}</p>}
      </div>
      <div className="flex min-h-[7em] flex-col items-center">
        {at && (
          <>
            <time className="text-[5em] leading-none font-semibold tabular-nums" dateTime={at.toISOString()}>
              {format.dateTime(at, { hour: "2-digit", minute: "2-digit" })}
            </time>
            <span className="text-[1.3em] text-muted-foreground">{format.dateTime(at, { weekday: "long", day: "numeric", month: "long" })}</span>
          </>
        )}
      </div>
      <Maintenance items={maintenance} names={names} />
    </div>
  );
}

// Maintenance, apart from the outages: what is in progress, and on the calm
// screen what is coming.
function Maintenance({ items, names }: { items: Item[]; names: Map<number, string> }) {
  const t = useTranslations("Screen");
  if (items.length === 0) return null;
  const title = t(items.some((i) => i.active) ? "focus.maintenance" : "focus.upcoming");
  return (
    <section className="flex w-full shrink-0 flex-col gap-[0.4em] text-left" aria-label={title}>
      <h2 className="text-center text-[0.9em] font-medium text-muted-foreground">{title}</h2>
      <div className="flex justify-center gap-[0.8em] *:max-w-[28em] *:min-w-0 *:flex-1">
        {items.slice(0, MAX_MAINTENANCE).map(({ m, active }) => (
          <MaintenanceNotice key={`${m.title} ${m.starts_at}`} maintenance={m} active={active} names={names} />
        ))}
      </div>
      <More count={items.length - MAX_MAINTENANCE} />
    </section>
  );
}

function Cards({ problems, names, now }: { problems: Problem[]; names: Map<number, string>; now: number | null }) {
  const t = useTranslations("Screen");
  const [ref, size] = useSize<HTMLUListElement>();
  const shown = problems.slice(0, MAX_CARDS);
  const grid = fitGrid(shown.length, 0, size.width, size.height, CARD_ASPECT);
  return (
    <>
      <ul
        ref={ref}
        aria-label={t("focus.problems")}
        className="grid min-h-0 min-w-0 flex-1 gap-[0.8em]"
        style={{
          gridTemplateColumns: `repeat(${grid.columns}, minmax(0, 1fr))`,
          gridTemplateRows: `repeat(${grid.rows}, minmax(0, 1fr))`,
        }}
      >
        {shown.map((p) =>
          p.kind === "incident" ? (
            <IncidentCard key={p.id} incident={p.incident} names={names} now={now} />
          ) : (
            <MonitorCard key={p.id} problem={p} now={now} />
          ),
        )}
      </ul>
      <More count={problems.length - shown.length} />
    </>
  );
}

// How long it has lasted, once the screen knows the time.
function Lasting({ since, now }: { since: string | null | undefined; now: number | null }) {
  const t = useTranslations("Screen");
  const duration = useDuration();
  if (!since || now === null) return null;
  return <span className="tabular-nums">{t("focus.lasting", { duration: duration(now - Date.parse(since)) })}</span>;
}

const CARD = "screen-tile min-h-0 overflow-hidden rounded-[0.6em] border-2 border-l-[0.6em]";
const CARD_BODY = "focus-card-body flex h-full flex-col gap-[0.45em] overflow-hidden p-[1em]";

function IncidentCard({ incident, names, now }: { incident: ScreenIncident; names: Map<number, string>; now: number | null }) {
  const tp = useTranslations("PublicStatus");
  const ti = useTranslations("Incidents");
  const format = useFormatter();
  const tone = IMPACT_TONES[incident.impact] ?? IMPACT_TONES.none;
  const monitors = affects(incident.monitors, names);
  return (
    <li className={cn(CARD, "bg-card", tone.border)} data-kind="incident" data-impact={incident.impact}>
      <div className={CARD_BODY}>
        <h2 className="flex shrink-0 items-start gap-[0.4em] text-[1.8em] leading-tight font-semibold">
          <TriangleAlertIcon className={cn("mt-[0.1em] size-[1em] shrink-0", tone.text)} aria-hidden />
          <span className="line-clamp-2">{incident.title}</span>
        </h2>
        <p className="shrink-0 text-[1.2em]">
          <span className={cn("font-semibold", tone.text)}>{tp(`impact.${incident.impact}`)}</span> · {ti(`status.${incident.status}`)} ·{" "}
          <Lasting since={incident.started_at} now={now} />
        </p>
        {monitors.length > 0 && (
          <p className="line-clamp-2 shrink-0 text-muted-foreground">
            {tp("affects", { monitors: format.list(monitors, { type: "conjunction" }) })}
          </p>
        )}
        {incident.update?.message && (
          // Fades at the foot of the card, so a long update doesn't end mid-line.
          <div className="min-h-0 flex-1 overflow-hidden border-t pt-[0.45em] [mask-image:linear-gradient(to_bottom,black_calc(100%_-_1.5em),transparent)]">
            <IncidentMarkdown className="gap-[0.3em] text-[1em]">{incident.update.message}</IncidentMarkdown>
          </div>
        )}
      </div>
    </li>
  );
}

const MONITOR_TONES = {
  down: { card: "border-destructive bg-destructive/20", text: "text-destructive" },
  degraded: { card: "border-warning bg-warning/15", text: "text-warning" },
};

function MonitorCard({ problem, now }: { problem: Extract<Problem, { kind: "monitor" }>; now: number | null }) {
  const t = useTranslations("Screen");
  const { monitor, details, incidents } = problem;
  const status = monitor.status === "down" ? "down" : "degraded";
  const tone = MONITOR_TONES[status];
  return (
    <li className={cn(CARD, tone.card)} data-kind="monitor" data-status={status}>
      <div className={CARD_BODY}>
        <h2 className="line-clamp-2 shrink-0 text-[2.2em] leading-tight font-semibold">{monitor.name}</h2>
        <p className="shrink-0 text-[1.4em]">
          <span className={cn("font-semibold", tone.text)}>{t(`focus.${status}`)}</span>{" "}
          <Lasting since={monitor.status_since} now={now} />
        </p>
        {incidents.length > 0 && (
          <p className="line-clamp-2 shrink-0 text-muted-foreground">{t("focus.partOf", { title: incidents[0].title })}</p>
        )}
        {details && <Failure details={details} />}
      </div>
    </li>
  );
}

// Token displays only: the last error, by location where the monitor runs
// from more than this server.
function Failure({ details }: { details: PrivateScreenMonitor }) {
  const t = useTranslations("Screen");
  const failing = details.locations.filter((l) => !l.offline && l.last_status === "down");
  const located = details.locations.some((l) => l.location !== MASTER);

  if (failing.length === 0 || !located) {
    const message = failing[0]?.last_message || details.last_message;
    if (!message) return null;
    return <p className="line-clamp-3 min-h-0 border-t pt-[0.45em] font-medium break-words">{message}</p>;
  }
  return (
    <div className="flex min-h-0 flex-col gap-[0.3em] overflow-hidden border-t pt-[0.45em]">
      <p className="text-[0.85em] text-muted-foreground">{t("focus.failing")}</p>
      <ul className="flex flex-col gap-[0.3em]" aria-label={t("focus.failing")}>
        {failing.slice(0, MAX_FAILING).map((l) => (
          <li key={l.location} className="line-clamp-2 break-words">
            <span className="font-semibold">{l.location === MASTER ? t("focus.thisServer") : l.name}</span>
            {l.last_message && <span>: {l.last_message}</span>}
          </li>
        ))}
      </ul>
      <More count={failing.length - MAX_FAILING} />
    </div>
  );
}
