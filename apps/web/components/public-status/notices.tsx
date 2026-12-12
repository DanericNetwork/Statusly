"use client";

import { cn } from "cn";
import { TriangleAlertIcon, WrenchIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";

import { IncidentMarkdown } from "@/components/incidents/markdown";
import type { PublicIncident, PublicIncidentUpdate, PublicMaintenance, PublicStatusPage } from "@/lib/public-status";

import { IMPACT_TONES } from "./impact";
import { useVisitorTime } from "./visitor-time";

// The page's notices above its monitors: open incidents first, then
// maintenance in effect and coming up. Every style shows the same ones.
export function Notices({ page }: { page: Pick<PublicStatusPage, "incidents" | "maintenance"> }) {
  const t = useTranslations("PublicStatus");
  if (page.incidents.length === 0 && page.maintenance.length === 0) return null;
  return (
    <section aria-label={t("notices")} className="sl-notices flex flex-col gap-3">
      {page.incidents.map((incident, i) => (
        <IncidentCard key={`i${i}`} incident={incident} />
      ))}
      {page.maintenance.map((m, i) => (
        <MaintenanceCard key={`m${i}`} maintenance={m} />
      ))}
    </section>
  );
}

function Update({ update }: { update: PublicIncidentUpdate }) {
  const t = useTranslations("Incidents");
  const time = useVisitorTime();
  return (
    <div className="sl-notice-update flex flex-col gap-1.5">
      <IncidentMarkdown>{update.message}</IncidentMarkdown>
      <p className="font-mono text-xs text-muted-foreground">
        {t(`status.${update.status}`)} · <time dateTime={update.created_at}>{time.moment(update.created_at)}</time>
      </p>
    </div>
  );
}

function Affects({ monitors }: { monitors: string[] }) {
  const t = useTranslations("PublicStatus");
  const format = useFormatter();
  if (monitors.length === 0) return null;
  return <p className="sl-notice-affects text-sm text-muted-foreground">{t("affects", { monitors: format.list(monitors, { type: "conjunction" }) })}</p>;
}

// An incident with its impact colour. An open one shows its latest update,
// with the earlier ones folded away; a past one (in the history, under its
// own heading) shows when it ran and its whole timeline, newest first.
export function IncidentCard({ incident, past = false }: { incident: PublicIncident; past?: boolean }) {
  const t = useTranslations("PublicStatus");
  const ti = useTranslations("Incidents");
  const time = useVisitorTime();
  const tone = IMPACT_TONES[incident.impact];
  const [latest, ...earlier] = incident.updates;
  const Heading = past ? "h3" : "h2";

  return (
    <article
      className={cn("sl-notice sl-incident flex flex-col gap-3 rounded-lg border border-l-4 bg-card p-4 shadow-node", tone.border)}
      data-impact={incident.impact}
      data-state={incident.status}
    >
      <header className="flex flex-col gap-1">
        <div className="flex items-start gap-2">
          <TriangleAlertIcon className={cn("mt-0.5 size-4 shrink-0", tone.text)} aria-hidden />
          <Heading className="sl-notice-title font-medium text-balance">{incident.title}</Heading>
        </div>
        <p className="sl-notice-state label-caps">
          <span className={tone.text}>{t(`impact.${incident.impact}`)}</span> · {ti(`status.${incident.status}`)}
        </p>
        {past && incident.resolved_at && (
          <p className="sl-notice-time font-mono text-xs text-muted-foreground">{time.range(incident.started_at, incident.resolved_at)}</p>
        )}
      </header>
      <Affects monitors={incident.monitors} />
      {past ? (
        <ol className="flex flex-col gap-4 border-l pl-4">
          {incident.updates.map((u, i) => (
            <li key={i}>
              <Update update={u} />
            </li>
          ))}
        </ol>
      ) : (
        <>
          {latest && <Update update={latest} />}
          {earlier.length > 0 && (
            <details className="text-sm">
              <summary className="cursor-pointer text-muted-foreground hover:text-foreground">
                {t("earlierUpdates", { count: earlier.length })}
              </summary>
              <ol className="mt-3 flex flex-col gap-4 border-l pl-4">
                {earlier.map((u, i) => (
                  <li key={i}>
                    <Update update={u} />
                  </li>
                ))}
              </ol>
            </details>
          )}
        </>
      )}
    </article>
  );
}

// A maintenance occurrence: in progress, coming up, or (in the history)
// done, with its times in the visitor's time zone.
export function MaintenanceCard({ maintenance, past = false }: { maintenance: PublicMaintenance; past?: boolean }) {
  const t = useTranslations("PublicStatus");
  const time = useVisitorTime();
  const state = past ? "done" : maintenance.active ? "active" : "scheduled";
  const Heading = past ? "h3" : "h2";

  return (
    <article
      className="sl-notice sl-maintenance flex flex-col gap-3 rounded-lg border border-l-4 border-l-maintenance bg-card p-4 shadow-node"
      data-state={state}
    >
      <header className="flex flex-col gap-1">
        <div className="flex items-start gap-2">
          <WrenchIcon className="mt-0.5 size-4 shrink-0 text-maintenance" aria-hidden />
          <Heading className="sl-notice-title font-medium text-balance">{maintenance.title}</Heading>
        </div>
        <p className="sl-notice-state label-caps">
          <span className="text-maintenance">{t(`maintenance.${state}`)}</span>
        </p>
        <p className="sl-notice-time font-mono text-xs text-muted-foreground">{time.range(maintenance.starts_at, maintenance.ends_at)}</p>
      </header>
      {maintenance.description && <p className="sl-notice-description text-sm whitespace-pre-line">{maintenance.description}</p>}
      <Affects monitors={maintenance.monitors} />
    </article>
  );
}
