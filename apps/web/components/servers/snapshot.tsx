"use client";

import { cn } from "cn";
import { TriangleAlertIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";

import { Progress } from "@/components/ui/progress";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useDuration } from "@/hooks/use-duration";
import { usedPercent, type ServerSnapshot } from "@/lib/monitors";
import { findBreach, type Breach } from "@/lib/servers";

import { useServerFormat } from "./format";

// The mark of a value past its threshold: a warning icon and, for screen
// readers, the threshold it is past. The value itself turns destructive
// where it is shown.
export function BreachMark({ breach }: { breach: Breach | undefined }) {
  const t = useTranslations("ServerMetrics");
  const f = useServerFormat();
  if (!breach) return null;
  return (
    <>
      <TriangleAlertIcon aria-hidden className="size-3.5 shrink-0 text-destructive" />
      <span className="sr-only">
        {t("breachedLabel", { threshold: breach.metric === "load" ? f.load(breach.threshold) : f.percent(breach.threshold) })}
      </span>
    </>
  );
}

// The newest sample of a server: CPU, memory, swap, load and uptime, then
// its disks and network interfaces. The values in `breaches` are marked as
// past their threshold.
export function Snapshot({ latest, breaches = [] }: { latest: ServerSnapshot; breaches?: readonly Breach[] }) {
  const t = useTranslations("ServerMetrics");
  const format = useFormatter();
  const f = useServerFormat();
  const duration = useDuration();
  const memory = usedPercent(latest.memory_used_bytes, latest.memory_total_bytes);
  const swap = usedPercent(latest.swap_used_bytes, latest.swap_total_bytes);
  const checkedAt = new Date(latest.checked_at);

  const cells = [
    { label: t("cpu"), value: f.percent(latest.cpu_percent), detail: null, breach: findBreach(breaches, "cpu") },
    {
      label: t("memory"),
      value: memory === null ? "—" : f.percent(memory),
      detail: t("usedOf", { used: f.bytes(latest.memory_used_bytes), total: f.bytes(latest.memory_total_bytes) }),
      breach: findBreach(breaches, "memory"),
    },
    {
      label: t("swap"),
      value: swap === null ? "—" : f.percent(swap),
      detail:
        swap === null ? t("noSwap") : t("usedOf", { used: f.bytes(latest.swap_used_bytes), total: f.bytes(latest.swap_total_bytes) }),
      breach: findBreach(breaches, "swap"),
    },
    {
      label: t("load"),
      value: [latest.load1, latest.load5, latest.load15].map(f.load).join(" · "),
      detail: t("loadMinutes"),
      breach: findBreach(breaches, "load"),
    },
    { label: t("uptime"), value: duration(latest.uptime_seconds * 1000), detail: null, breach: undefined },
  ];

  return (
    <div className="flex flex-col gap-3">
      <div className="grid grid-cols-2 gap-px border bg-border shadow-node md:grid-cols-5">
        {cells.map((c) => (
          <div key={c.label} className="flex flex-col gap-1 bg-card px-4 py-3">
            <span className="label-caps text-muted-foreground">{c.label}</span>
            <span className={cn("flex items-center gap-1.5 font-mono text-lg tabular-nums", c.breach && "text-destructive")}>
              {c.value}
              <BreachMark breach={c.breach} />
            </span>
            {c.detail && <span className="text-xs text-muted-foreground">{c.detail}</span>}
          </div>
        ))}
      </div>
      <p className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-muted-foreground">
        {latest.os && <span>{latest.os}</span>}
        {latest.kernel && <span className="font-mono">{t("kernel", { kernel: latest.kernel })}</span>}
        <span title={format.dateTime(checkedAt, { dateStyle: "full", timeStyle: "medium" })}>
          {t("measuredAt", { at: format.dateTime(checkedAt, { dateStyle: "medium", timeStyle: "medium" }) })}
        </span>
      </p>

      <div className="grid gap-3 lg:grid-cols-2">
        <div className="border bg-card shadow-node">
          <Table aria-label={t("disks")}>
            <TableHeader>
              <TableRow>
                <TableHead>{t("mount")}</TableHead>
                <TableHead>{t("fsType")}</TableHead>
                <TableHead className="text-right">{t("used")}</TableHead>
                <TableHead className="w-40">{t("usage")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {latest.disks.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={4} className="text-center text-muted-foreground">
                    {t("noDisks")}
                  </TableCell>
                </TableRow>
              ) : (
                latest.disks.map((d) => {
                  const breach = findBreach(breaches, "disk", d.mount);
                  return (
                    <TableRow key={d.mount}>
                      <TableCell className="max-w-48 truncate font-mono text-xs" title={d.mount}>
                        {d.mount}
                      </TableCell>
                      <TableCell className="font-mono text-xs text-muted-foreground">{d.fs_type}</TableCell>
                      <TableCell className="text-right font-mono text-xs whitespace-nowrap tabular-nums">
                        {t("usedOf", { used: f.bytes(d.used_bytes), total: f.bytes(d.total_bytes) })}
                      </TableCell>
                      <TableCell>
                        <div className={cn("flex items-center gap-2", breach && "text-destructive")}>
                          <Progress
                            value={d.used_percent}
                            aria-label={t("usageOf", { mount: d.mount })}
                            className={cn("flex-1", breach && "[&_[data-slot=progress-indicator]]:bg-destructive")}
                          />
                          <span className="flex min-w-12 items-center justify-end gap-1 font-mono text-xs tabular-nums">
                            <BreachMark breach={breach} />
                            {f.percent(d.used_percent)}
                          </span>
                        </div>
                      </TableCell>
                    </TableRow>
                  );
                })
              )}
            </TableBody>
          </Table>
        </div>

        <div className="border bg-card shadow-node">
          <Table aria-label={t("network")}>
            <TableHeader>
              <TableRow>
                <TableHead>{t("interface")}</TableHead>
                <TableHead className="text-right">{t("received")}</TableHead>
                <TableHead className="text-right">{t("sent")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {latest.interfaces.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={3} className="text-center text-muted-foreground">
                    {t("noInterfaces")}
                  </TableCell>
                </TableRow>
              ) : (
                latest.interfaces.map((i) => (
                  <TableRow key={i.name}>
                    <TableCell className="font-mono text-xs">{i.name}</TableCell>
                    <TableCell className="text-right font-mono text-xs whitespace-nowrap tabular-nums">
                      {f.rate(i.rx_bytes_per_second)}
                    </TableCell>
                    <TableCell className="text-right font-mono text-xs whitespace-nowrap tabular-nums">
                      {f.rate(i.tx_bytes_per_second)}
                    </TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        </div>
      </div>
    </div>
  );
}
