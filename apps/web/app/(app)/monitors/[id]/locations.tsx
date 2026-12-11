"use client";

import { useFormatter, useNow, useTranslations } from "next-intl";
import { useEffect, useState } from "react";

import { StatusDot } from "@/components/monitors/status-dot";
import { Badge } from "@/components/ui/badge";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useLocationName } from "@/hooks/use-agent-summaries";
import type { AgentSummary } from "@/lib/agents";
import { monitorLocations, type LocationState } from "@/lib/monitors";

// The status of each place the monitor runs from, in the monitor's order,
// with its newest check. Read again each time `reload` changes; a failed
// read keeps the rows read before. `agents` names the agents; null while
// they aren't known.
export function Locations({
  monitorId,
  reload,
  agents,
}: {
  monitorId: number;
  reload: number;
  agents: readonly AgentSummary[] | null;
}) {
  const t = useTranslations("Monitor");
  const tm = useTranslations("Monitors");
  const format = useFormatter();
  const now = useNow({ updateInterval: 30_000 });
  const locationName = useLocationName(agents);
  const [states, setStates] = useState<LocationState[] | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    let current = true;
    monitorLocations(monitorId).then(
      (list) => {
        if (!current) return;
        setStates(list);
        setFailed(false);
      },
      () => current && setFailed(true),
    );
    return () => {
      current = false;
    };
  }, [monitorId, reload]);

  if (!states) {
    return failed ? <p className="text-sm text-muted-foreground">{t("historyFailed")}</p> : <Skeleton className="h-24 w-full" />;
  }

  return (
    <div className="border bg-card shadow-node">
      <Table aria-label={t("locations")}>
        <TableHeader>
          <TableRow>
            <TableHead>{t("source")}</TableHead>
            <TableHead>{t("status")}</TableHead>
            <TableHead className="text-right">{t("responseTime")}</TableHead>
            <TableHead>{t("checkedAt")}</TableHead>
            <TableHead>{t("message")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {states.map((s) => {
            const last = s.last_check;
            const at = last ? new Date(last.checked_at) : null;
            return (
              <TableRow key={s.location}>
                <TableCell className="whitespace-nowrap font-medium">{locationName(s.location)}</TableCell>
                <TableCell>
                  <span className="flex flex-wrap items-center gap-2">
                    <StatusDot status={s.status} />
                    {tm(`status.${s.status}`)}
                    {!s.counts && <Badge variant="outline">{t("locationNotCounted")}</Badge>}
                  </span>
                </TableCell>
                <TableCell className="text-right font-mono text-xs tabular-nums">
                  {last?.latency_ms != null ? (
                    format.number(last.latency_ms, { style: "unit", unit: "millisecond", unitDisplay: "short" })
                  ) : (
                    <span className="text-muted-foreground">—</span>
                  )}
                </TableCell>
                <TableCell className="whitespace-nowrap text-muted-foreground">
                  {at ? (
                    <time dateTime={last?.checked_at} title={format.dateTime(at, { dateStyle: "medium", timeStyle: "medium" })}>
                      {/* `now` ticks every 30 s, so a check that just arrived can be newer. */}
                      {format.relativeTime(at, Math.max(now.getTime(), at.getTime()))}
                    </time>
                  ) : (
                    t("locationNoChecks")
                  )}
                </TableCell>
                <TableCell className="max-w-80 truncate font-mono text-xs text-muted-foreground" title={last?.message}>
                  {last?.message || "—"}
                </TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </Table>
    </div>
  );
}
