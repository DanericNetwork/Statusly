"use client";

import { BellIcon } from "lucide-react";
import { useFormatter, useNow, useTranslations } from "next-intl";
import { useEffect, useState } from "react";

import { channelType } from "@/components/notifications/types";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { monitorNotifications, type DeliveriesPage, type DeliveryStatus } from "@/lib/notifications";

const STATUS_BADGE: Record<DeliveryStatus, "default" | "secondary" | "outline" | "destructive"> = {
  sent: "secondary",
  pending: "outline",
  retrying: "outline",
  failed: "destructive",
};

// Puts a fresh first page in front of the pages already shown. The newest
// notifications are the ones still being sent, and those are on the first
// page, so its rows replace the shown ones with the same id.
function merge(shown: DeliveriesPage | null, first: DeliveriesPage): DeliveriesPage {
  if (!shown || shown.notifications.length <= first.notifications.length) return first;
  const fresh = new Set(first.notifications.map((n) => n.id));
  return { notifications: [...first.notifications, ...shown.notifications.filter((n) => !fresh.has(n.id))], next: shown.next };
}

// The notifications of the monitor's events, newest first: which channel
// each went to and how its sends went, with the last error. The first page
// is read again each time `reload` changes.
export function Notifications({ monitorId, reload }: { monitorId: number; reload: number }) {
  const t = useTranslations("Monitor");
  const format = useFormatter();
  const now = useNow({ updateInterval: 10_000 });
  const [page, setPage] = useState<DeliveriesPage | null>(null);
  const [failed, setFailed] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);

  useEffect(() => {
    let current = true;
    monitorNotifications(monitorId).then(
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
      const older = await monitorNotifications(monitorId, page.next);
      setPage((shown) => (shown ? { notifications: [...shown.notifications, ...older.notifications], next: older.next } : shown));
    } catch {
      setFailed(true);
    } finally {
      setLoadingMore(false);
    }
  }

  const when = (at: string) => format.dateTime(new Date(at), { dateStyle: "medium", timeStyle: "short" });
  // The event names come from the backend; an unknown one shows as it is.
  const hasEvent = t.has as (key: string) => boolean;
  const eventText = (event: string) => (hasEvent(`events.${event}`) ? t(`events.${event}` as "events.monitor_down") : event);

  if (!page) {
    return failed ? <p className="text-sm text-muted-foreground">{t("historyFailed")}</p> : <Skeleton className="h-32 w-full" />;
  }
  if (page.notifications.length === 0) {
    return (
      <p className="border border-dashed border-input bg-card/50 px-6 py-8 text-center text-sm text-muted-foreground">
        {t("noNotifications")}
      </p>
    );
  }

  return (
    <div className="flex flex-col gap-3">
      <div className="border bg-card shadow-node">
        <Table aria-label={t("notifications")}>
          <TableHeader>
            <TableRow>
              <TableHead>{t("time")}</TableHead>
              <TableHead>{t("event")}</TableHead>
              <TableHead>{t("channel")}</TableHead>
              <TableHead>{t("delivery")}</TableHead>
              <TableHead>{t("lastError")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {page.notifications.map((n) => {
              const Icon = channelType(n.channel.type)?.icon ?? BellIcon;
              const next = n.next_attempt_at ? new Date(n.next_attempt_at) : null;
              return (
                <TableRow key={n.id}>
                  <TableCell className="whitespace-nowrap">{when(n.created_at)}</TableCell>
                  <TableCell className="whitespace-nowrap">{eventText(n.event)}</TableCell>
                  <TableCell>
                    <span className="flex items-center gap-2">
                      <Icon className="size-4 shrink-0 text-muted-foreground" aria-hidden />
                      <span className="truncate">{n.channel.name}</span>
                    </span>
                  </TableCell>
                  <TableCell>
                    <div className="flex flex-col items-start gap-1">
                      <Badge variant={STATUS_BADGE[n.status]}>{t(`deliveryStatus.${n.status}`)}</Badge>
                      <span className="text-xs whitespace-nowrap text-muted-foreground">
                        {n.status === "sent" && n.sent_at
                          ? t("sentAt", { at: when(n.sent_at), attempts: n.attempts })
                          : n.status === "retrying" && next
                            ? t("nextTry", { attempts: n.attempts, at: format.relativeTime(next, Math.min(now.getTime(), next.getTime())) })
                            : t("attempts", { attempts: n.attempts })}
                      </span>
                    </div>
                  </TableCell>
                  <TableCell className="max-w-80 truncate font-mono text-xs text-muted-foreground" title={n.last_error ?? undefined}>
                    {n.last_error || "—"}
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      </div>
      {failed && <p className="text-sm text-muted-foreground">{t("historyFailed")}</p>}
      {page.next && (
        <Button variant="outline" size="sm" className="self-start" disabled={loadingMore} onClick={() => void more()}>
          {t("showMore")}
        </Button>
      )}
    </div>
  );
}
