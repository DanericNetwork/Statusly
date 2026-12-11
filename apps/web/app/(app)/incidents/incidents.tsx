"use client";

import { PlusIcon, SirenIcon } from "lucide-react";
import Link from "next/link";
import { useFormatter, useTranslations } from "next-intl";
import { useCallback, useEffect, useState } from "react";

import { ImpactBadge, StatusBadge } from "@/components/incidents/badges";
import { CreateIncidentDialog } from "@/components/incidents/create-incident-dialog";
import { Button } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { listIncidents, type Incident } from "@/lib/incidents";

type State = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; incidents: Incident[] };

// Every incident: the open ones, then the resolved ones, each in the
// backend's order.
export function Incidents() {
  const t = useTranslations("Incidents");
  const [state, setState] = useState<State>({ kind: "loading" });
  const [creating, setCreating] = useState(false);

  const load = useCallback(() => {
    listIncidents().then(
      (incidents) => setState({ kind: "ready", incidents }),
      () => setState({ kind: "failed" }),
    );
  }, []);

  useEffect(load, [load]);

  if (state.kind === "loading") {
    return (
      <div className="flex flex-col gap-4" aria-busy>
        <Skeleton className="h-8 w-40" />
        <Skeleton className="h-48 w-full" />
      </div>
    );
  }

  if (state.kind === "failed") {
    return (
      <div className="flex flex-col items-start gap-4">
        <p className="text-muted-foreground">{t("loadFailed")}</p>
        <Button
          variant="outline"
          onClick={() => {
            setState({ kind: "loading" });
            load();
          }}
        >
          {t("retry")}
        </Button>
      </div>
    );
  }

  const dialog = <CreateIncidentDialog open={creating} onOpenChange={setCreating} />;

  if (state.incidents.length === 0) {
    return (
      <>
        <Empty className="border border-dashed border-input bg-card/50 py-16">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <SirenIcon />
            </EmptyMedia>
            <EmptyTitle>{t("empty")}</EmptyTitle>
            <EmptyDescription>{t("emptyDescription")}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button onClick={() => setCreating(true)}>
              <PlusIcon />
              {t("create")}
            </Button>
          </EmptyContent>
        </Empty>
        {dialog}
      </>
    );
  }

  const open = state.incidents.filter((i) => i.status !== "resolved");
  const resolved = state.incidents.filter((i) => i.status === "resolved");

  return (
    <div className="flex flex-col gap-8">
      <Button className="self-start" onClick={() => setCreating(true)}>
        <PlusIcon />
        {t("create")}
      </Button>
      <IncidentSection id="open-incidents" title={t("open")} emptyText={t("noOpen")} incidents={open} />
      <IncidentSection id="resolved-incidents" title={t("resolved")} emptyText={t("noResolved")} incidents={resolved} />
      {dialog}
    </div>
  );
}

function IncidentSection({
  id,
  title,
  emptyText,
  incidents,
}: {
  id: string;
  title: string;
  emptyText: string;
  incidents: Incident[];
}) {
  const t = useTranslations("Incidents");
  const format = useFormatter();
  const when = (at: string) => format.dateTime(new Date(at), { dateStyle: "medium", timeStyle: "short" });

  return (
    <section aria-labelledby={id} className="flex flex-col gap-3">
      <h2 id={id} className="label-caps text-muted-foreground">
        {title}
      </h2>
      {incidents.length === 0 ? (
        <p className="border border-dashed border-input bg-card/50 px-6 py-8 text-center text-sm text-muted-foreground">
          {emptyText}
        </p>
      ) : (
        <div className="border bg-card shadow-node">
          <Table aria-labelledby={id}>
            <TableHeader>
              <TableRow>
                <TableHead>{t("incident")}</TableHead>
                <TableHead className="w-28">{t("impactLabel")}</TableHead>
                <TableHead className="w-32">{t("statusLabel")}</TableHead>
                <TableHead className="hidden md:table-cell">{t("started")}</TableHead>
                <TableHead className="hidden md:table-cell">{t("resolvedAt")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {incidents.map((incident) => (
                <TableRow key={incident.id}>
                  <TableCell>
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <Link href={`/incidents/${incident.id}`} className="truncate font-medium hover:underline">
                        {incident.title}
                      </Link>
                      <span className="truncate text-xs text-muted-foreground">
                        {incident.monitors.length > 0 ? incident.monitors.map((m) => m.name).join(", ") : t("noAffectedMonitors")}
                      </span>
                    </div>
                  </TableCell>
                  <TableCell>
                    <ImpactBadge impact={incident.impact} />
                  </TableCell>
                  <TableCell>
                    <StatusBadge status={incident.status} />
                  </TableCell>
                  <TableCell className="hidden whitespace-nowrap md:table-cell">{when(incident.started_at)}</TableCell>
                  <TableCell className="hidden whitespace-nowrap md:table-cell">
                    {incident.resolved_at ? when(incident.resolved_at) : "—"}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </section>
  );
}
