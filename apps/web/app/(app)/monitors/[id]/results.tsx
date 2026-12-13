"use client";

import { ChevronLeftIcon, ChevronRightIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";
import { useEffect, useState } from "react";

import { MaintenanceBadge } from "@/components/monitors/maintenance-badge";
import { StatusDot } from "@/components/monitors/status-dot";
import { Button } from "@/components/ui/button";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useLocationName } from "@/hooks/use-agent-summaries";
import type { AgentSummary } from "@/lib/agents";
import { monitorResults, type ResultsPage } from "@/lib/monitors";

// The filter's item for every location; a select item can't be empty.
const ALL_LOCATIONS = "*";

// The monitor's latest checks, a page at a time, newest first, each with
// the place it was checked from. `cursors` holds the `before` of every page
// up to the one shown: null for the first. The first page is read again
// each time `reload` changes while it is shown, so new checks appear at the
// top. `agents` names the agents; null while they aren't known. With
// several `locations`, the checks can be narrowed to one of them.
export function Results({
  monitorId,
  reload,
  agents,
  locations,
}: {
  monitorId: number;
  reload: number;
  agents: readonly AgentSummary[] | null;
  locations: readonly string[];
}) {
  const t = useTranslations("Monitor");
  const tm = useTranslations("Monitors");
  const format = useFormatter();
  const locationName = useLocationName(agents);
  const [cursors, setCursors] = useState<(string | null)[]>([null]);
  // The location to show the checks of; null for all.
  const [location, setLocation] = useState<string | null>(null);
  const [page, setPage] = useState<ResultsPage | null>(null);
  const [failed, setFailed] = useState(false);
  const before = cursors.at(-1) ?? null;
  // Later pages don't follow `reload`: rows moving under the reader would
  // be worse than a page that is a few checks old.
  const reloadKey = before === null ? reload : 0;

  useEffect(() => {
    let current = true;
    monitorResults(monitorId, before, location).then(
      (p) => {
        if (!current) return;
        setPage(p);
        setFailed(false);
      },
      () => current && setFailed(true),
    );
    return () => {
      current = false;
    };
  }, [monitorId, before, location, reloadKey]);

  const filter = locations.length > 1 && (
    <Select
      value={location ?? ALL_LOCATIONS}
      onValueChange={(v) => {
        setLocation(v === ALL_LOCATIONS ? null : v);
        setCursors([null]);
      }}
    >
      <SelectTrigger className="w-full sm:w-56" aria-label={t("locationFilter")}>
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={ALL_LOCATIONS}>{t("allLocations")}</SelectItem>
        {locations.map((l) => (
          <SelectItem key={l} value={l}>
            {locationName(l)}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );

  if (!page) {
    return failed ? <p className="text-sm text-muted-foreground">{t("historyFailed")}</p> : <Skeleton className="h-64 w-full" />;
  }
  if (page.results.length === 0 && cursors.length === 1) {
    return (
      <div className="flex flex-col gap-3">
        {filter}
        <p className="border border-dashed border-input bg-card/50 px-6 py-8 text-center text-sm text-muted-foreground">
          {t("noResults")}
        </p>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-3">
      {filter}
      <div className="border bg-card shadow-node">
        <Table aria-label={t("results")}>
          <TableHeader>
            <TableRow>
              <TableHead>{t("checkedAt")}</TableHead>
              <TableHead>{t("status")}</TableHead>
              <TableHead className="text-right">{t("responseTime")}</TableHead>
              <TableHead>{t("source")}</TableHead>
              <TableHead>{t("message")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {page.results.map((r) => (
              <TableRow key={r.id}>
                <TableCell className="whitespace-nowrap">
                  {format.dateTime(new Date(r.checked_at), { dateStyle: "medium", timeStyle: "medium" })}
                </TableCell>
                <TableCell>
                  <span className="flex items-center gap-2">
                    <StatusDot status={r.status} />
                    {tm(`status.${r.status}`)}
                    {r.maintenance && <MaintenanceBadge />}
                  </span>
                </TableCell>
                <TableCell className="text-right font-mono text-xs tabular-nums">
                  {r.latency_ms === null ? (
                    <span className="text-muted-foreground">—</span>
                  ) : (
                    format.number(r.latency_ms, { style: "unit", unit: "millisecond", unitDisplay: "short" })
                  )}
                </TableCell>
                <TableCell className="whitespace-nowrap">{locationName(r.source)}</TableCell>
                <TableCell className="max-w-80 truncate font-mono text-xs text-muted-foreground" title={r.message}>
                  {r.message || "—"}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
      <div className="flex items-center gap-2">
        <Button
          variant="outline"
          size="sm"
          disabled={cursors.length === 1}
          onClick={() => setCursors((c) => (c.length > 1 ? c.slice(0, -1) : c))}
        >
          <ChevronLeftIcon />
          {t("newer")}
        </Button>
        <Button
          variant="outline"
          size="sm"
          disabled={!page.next}
          onClick={() => {
            const next = page.next;
            if (next) setCursors((c) => [...c, next]);
          }}
        >
          {t("older")}
          <ChevronRightIcon />
        </Button>
        <span className="ml-2 text-xs text-muted-foreground tabular-nums">{t("page", { page: cursors.length })}</span>
        {failed && <span className="text-sm text-muted-foreground">{t("historyFailed")}</span>}
      </div>
    </div>
  );
}
