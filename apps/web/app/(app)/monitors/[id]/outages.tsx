"use client";

import { SirenIcon } from "lucide-react";
import { useFormatter, useNow, useTranslations } from "next-intl";
import { useEffect, useState } from "react";

import { CreateIncidentDialog, type IncidentPrefill } from "@/components/incidents/create-incident-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { monitorOutages, type OutagesPage } from "@/lib/monitors";

const UNITS = [
  [86_400, "day"],
  [3_600, "hour"],
  [60, "minute"],
  [1, "second"],
] as const;

// A length of time as its two largest units, such as "2h 5m".
export function useDuration(): (ms: number) => string {
  const format = useFormatter();
  return (ms) => {
    let left = Math.max(0, Math.round(ms / 1000));
    const parts: string[] = [];
    for (const [seconds, unit] of UNITS) {
      const n = Math.floor(left / seconds);
      if (parts.length > 0 || n > 0 || seconds === 1) {
        parts.push(format.number(n, { style: "unit", unit, unitDisplay: "narrow" }));
        left -= n * seconds;
      }
      if (parts.length === 2) break;
    }
    return parts.join(" ");
  };
}

// Puts a fresh first page in front of the pages already shown. Only the
// newest outages change (a new one, or the end of the ongoing one), and
// those are on the first page.
function merge(shown: OutagesPage | null, first: OutagesPage): OutagesPage {
  if (!shown || shown.outages.length <= first.outages.length) return first;
  const fresh = new Set(first.outages.map((o) => o.id));
  return { outages: [...first.outages, ...shown.outages.filter((o) => !fresh.has(o.id))], next: shown.next };
}

// The monitor's outages, newest first: when each started and ended, how long
// it lasted and why. The first page is read again each time `reload` changes.
// Each can open an incident about this monitor from when it started.
export function Outages({ monitorId, reload }: { monitorId: number; reload: number }) {
  const t = useTranslations("Monitor");
  const format = useFormatter();
  const duration = useDuration();
  const now = useNow({ updateInterval: 10_000 });
  const [page, setPage] = useState<OutagesPage | null>(null);
  const [failed, setFailed] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [incidentOpen, setIncidentOpen] = useState(false);
  const [prefill, setPrefill] = useState<IncidentPrefill>({});

  useEffect(() => {
    let current = true;
    monitorOutages(monitorId).then(
      (first) => {
        if (!current) return;
        setPage((shown) => merge(shown, first));
        setFailed(false);
      },
      () => current && setFailed(true),
    );
    return () => {
      current = false;
    };
  }, [monitorId, reload]);

  async function more() {
    if (!page?.next) return;
    setLoadingMore(true);
    try {
      const older = await monitorOutages(monitorId, page.next);
      setPage((shown) => (shown ? { outages: [...shown.outages, ...older.outages], next: older.next } : shown));
    } catch {
      setFailed(true);
    } finally {
      setLoadingMore(false);
    }
  }

  const when = (at: string) => format.dateTime(new Date(at), { dateStyle: "medium", timeStyle: "short" });

  if (!page) {
    return failed ? <p className="text-sm text-muted-foreground">{t("historyFailed")}</p> : <Skeleton className="h-32 w-full" />;
  }
  if (page.outages.length === 0) {
    return (
      <p className="border border-dashed border-input bg-card/50 px-6 py-8 text-center text-sm text-muted-foreground">
        {t("noOutages")}
      </p>
    );
  }

  return (
    <div className="flex flex-col gap-3">
      <div className="border bg-card shadow-node">
        <Table aria-label={t("outages")}>
          <TableHeader>
            <TableRow>
              <TableHead>{t("started")}</TableHead>
              <TableHead>{t("ended")}</TableHead>
              <TableHead className="text-right">{t("duration")}</TableHead>
              <TableHead>{t("message")}</TableHead>
              <TableHead className="w-12">
                <span className="sr-only">{t("actions")}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {page.outages.map((o) => (
              <TableRow key={o.id}>
                <TableCell className="whitespace-nowrap">{when(o.started_at)}</TableCell>
                <TableCell className="whitespace-nowrap">
                  {o.ended_at ? when(o.ended_at) : <Badge variant="destructive">{t("ongoing")}</Badge>}
                </TableCell>
                <TableCell className="text-right font-mono text-xs whitespace-nowrap tabular-nums">
                  {duration((o.ended_at ? Date.parse(o.ended_at) : now.getTime()) - Date.parse(o.started_at))}
                </TableCell>
                <TableCell className="max-w-80 truncate font-mono text-xs text-muted-foreground" title={o.message}>
                  {o.message || "—"}
                </TableCell>
                <TableCell className="text-right">
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => {
                      setPrefill({ monitorIds: [monitorId], startedAt: o.started_at });
                      setIncidentOpen(true);
                    }}
                  >
                    <SirenIcon />
                    {t("createIncident")}
                  </Button>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
      {failed && <p className="text-sm text-muted-foreground">{t("historyFailed")}</p>}
      {page.next && (
        <Button variant="outline" size="sm" className="self-start" disabled={loadingMore} onClick={() => void more()}>
          {t("showMore")}
        </Button>
      )}
      <CreateIncidentDialog open={incidentOpen} onOpenChange={setIncidentOpen} initial={prefill} />
    </div>
  );
}
