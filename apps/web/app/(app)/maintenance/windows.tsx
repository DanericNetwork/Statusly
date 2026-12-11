"use client";

import { BellIcon, MoreHorizontalIcon, PencilIcon, PlusIcon, SquareIcon, Trash2Icon, WrenchIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";
import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";

import { WindowDialog } from "@/components/maintenance/window-dialog";
import { MaintenanceBadge } from "@/components/monitors/maintenance-badge";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useLiveEvents, type MonitorStateEvent } from "@/hooks/use-live-events";
import { errorCode } from "@/lib/api";
import { groupWindows, maintenanceApi, type MaintenanceList, type MaintenanceWindow } from "@/lib/maintenance";

type State = { kind: "loading" } | { kind: "failed" } | ({ kind: "ready" } & MaintenanceList);

// How often the list is read again, so a window that starts or ends shows
// in its new group without a reload.
const REFRESH_MS = 30_000;

// A wall time ("YYYY-MM-DDTHH:MM") as a Date to format in UTC, so it shows
// as written, whatever the viewer's zone.
function wallTime(at: string): Date {
  return new Date(`${at}:00Z`);
}

// The maintenance windows, grouped into active, upcoming (with the
// disabled ones) and past.
export function Windows() {
  const t = useTranslations("Maintenance");
  const format = useFormatter();
  const [state, setState] = useState<State>({ kind: "loading" });
  const [editing, setEditing] = useState<MaintenanceWindow | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [removing, setRemoving] = useState<MaintenanceWindow | null>(null);
  const [confirmOpen, setConfirmOpen] = useState(false);

  const load = useCallback(() => {
    maintenanceApi.list().then(
      (list) => setState({ kind: "ready", ...list }),
      () => setState((s) => (s.kind === "ready" ? s : { kind: "failed" })),
    );
  }, []);

  useEffect(() => {
    load();
    const timer = window.setInterval(load, REFRESH_MS);
    return () => window.clearInterval(timer);
  }, [load]);

  useLiveEvents({
    onOpen: load,
    monitor_state: (e: MonitorStateEvent) => {
      if (e.from === "maintenance" || e.to === "maintenance") load();
    },
  });

  // Puts a changed or new window in the list, kept in title order.
  function put(w: MaintenanceWindow) {
    setState((s) => {
      if (s.kind !== "ready") return s;
      const windows = [...s.windows.filter((o) => o.id !== w.id), w].sort((a, b) => a.title.localeCompare(b.title) || a.id - b.id);
      return { ...s, windows };
    });
  }

  function edit(w: MaintenanceWindow | null) {
    setEditing(w);
    setDialogOpen(true);
  }

  async function endNow(w: MaintenanceWindow) {
    try {
      put(await maintenanceApi.endNow(w.id));
      toast.success(t("endedToast", { title: w.title }));
    } catch (err) {
      if (errorCode(err) === "not_active") {
        toast.error(t("notActive", { title: w.title }));
        load();
      } else {
        toast.error(t("failed"));
      }
    }
  }

  async function remove() {
    if (!removing) return;
    try {
      await maintenanceApi.remove(removing.id);
      setState((s) => (s.kind === "ready" ? { ...s, windows: s.windows.filter((w) => w.id !== removing.id) } : s));
      toast.success(t("deletedToast", { title: removing.title }));
    } catch {
      toast.error(t("failed"));
    }
  }

  if (state.kind === "loading") {
    return (
      <div className="flex flex-col gap-4" aria-busy>
        <Skeleton className="h-8 w-32" />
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

  const dialog = (
    <WindowDialog
      open={dialogOpen}
      onOpenChange={setDialogOpen}
      window={editing}
      locations={state.locations}
      onSaved={(saved) => {
        put(saved);
        setDialogOpen(false);
      }}
    />
  );

  if (state.windows.length === 0) {
    return (
      <>
        <Empty className="border border-dashed border-input bg-card/50 py-16">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <WrenchIcon />
            </EmptyMedia>
            <EmptyTitle>{t("empty")}</EmptyTitle>
            <EmptyDescription>{t("emptyDescription")}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button onClick={() => edit(null)}>
              <PlusIcon />
              {t("add")}
            </Button>
          </EmptyContent>
        </Empty>
        {dialog}
      </>
    );
  }

  const clock = (at: string) => format.dateTime(wallTime(at), { timeStyle: "short", timeZone: "UTC" });
  const day = (at: string) => format.dateTime(wallTime(at), { day: "numeric", month: "short", timeZone: "UTC" });

  function summary(w: MaintenanceWindow): string {
    const values = { from: clock(w.starts_at), to: clock(w.ends_at), zone: w.time_zone };
    switch (w.recurrence) {
      case "once":
        return t("summary.once", { ...values, start: day(w.starts_at), end: day(w.ends_at) });
      case "daily":
        return t("summary.daily", values);
      case "weekly":
        return t("summary.weekly", {
          ...values,
          days: format.list(
            w.weekdays.map((d) => format.dateTime(new Date(Date.UTC(2023, 0, 1 + d)), { weekday: "short", timeZone: "UTC" })),
            { type: "conjunction", style: "narrow" },
          ),
        });
      case "monthly":
        return t("summary.monthly", { ...values, day: w.day_of_month ?? 1 });
    }
  }

  function occurrence(w: MaintenanceWindow): string {
    const range = (o: { starts_at: string; ends_at: string }) =>
      format.dateTimeRange(new Date(o.starts_at), new Date(o.ends_at), { dateStyle: "medium", timeStyle: "short" });
    if (w.current) return t("currentOccurrence", { range: range(w.current) });
    if (w.next) return t("nextOccurrence", { range: range(w.next) });
    return t("noOccurrence");
  }

  const groups = groupWindows(state.windows);
  const sections = [
    { key: "active", windows: groups.active },
    { key: "upcoming", windows: groups.upcoming },
    { key: "past", windows: groups.past },
  ] as const;

  return (
    <div className="flex flex-col gap-6">
      <Button className="self-start" onClick={() => edit(null)}>
        <PlusIcon />
        {t("add")}
      </Button>

      {sections.map(
        ({ key, windows }) =>
          windows.length > 0 && (
            <section key={key} className="flex flex-col gap-2">
              <h2 className="font-heading text-sm font-medium text-muted-foreground">{t(`groups.${key}`)}</h2>
              <div className="border bg-card shadow-node">
                <Table aria-label={t(`groups.${key}`)}>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t("window")}</TableHead>
                      <TableHead className="hidden md:table-cell">{t("when")}</TableHead>
                      <TableHead className="hidden sm:table-cell">{t("covers")}</TableHead>
                      <TableHead className="w-12">
                        <span className="sr-only">{t("actions")}</span>
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {windows.map((w) => (
                      <TableRow key={w.id} className={w.state === "past" || w.state === "disabled" ? "text-muted-foreground" : undefined}>
                        <TableCell>
                          <div className="flex min-w-0 flex-col">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="truncate font-medium">{w.title}</span>
                              {w.state === "active" && <MaintenanceBadge />}
                              {w.state === "disabled" && <Badge variant="outline">{t("disabled")}</Badge>}
                              {w.notify && <BellIcon className="size-3.5 text-muted-foreground" aria-label={t("notifies")} />}
                            </div>
                            <span className="text-xs text-muted-foreground">{summary(w)}</span>
                          </div>
                        </TableCell>
                        <TableCell className="hidden md:table-cell">{occurrence(w)}</TableCell>
                        <TableCell className="hidden sm:table-cell">
                          {t("coverage", { monitors: w.monitor_ids.length, agents: w.locations.length })}
                        </TableCell>
                        <TableCell className="text-right">
                          <DropdownMenu modal={false}>
                            <DropdownMenuTrigger asChild>
                              <Button variant="ghost" size="icon-sm" aria-label={t("actionsFor", { title: w.title })}>
                                <MoreHorizontalIcon />
                              </Button>
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end" className="min-w-44">
                              <DropdownMenuItem onSelect={() => edit(w)}>
                                <PencilIcon />
                                {t("edit")}
                              </DropdownMenuItem>
                              {w.state === "active" && (
                                <DropdownMenuItem onSelect={() => void endNow(w)}>
                                  <SquareIcon />
                                  {t("endNow")}
                                </DropdownMenuItem>
                              )}
                              <DropdownMenuSeparator />
                              <DropdownMenuItem
                                variant="destructive"
                                onSelect={() => {
                                  setRemoving(w);
                                  setConfirmOpen(true);
                                }}
                              >
                                <Trash2Icon />
                                {t("delete")}
                              </DropdownMenuItem>
                            </DropdownMenuContent>
                          </DropdownMenu>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </div>
            </section>
          ),
      )}

      {dialog}

      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent>
          {removing && (
            <>
              <AlertDialogHeader>
                <AlertDialogTitle>{t("deleteTitle", { title: removing.title })}</AlertDialogTitle>
                <AlertDialogDescription>{t("deleteDescription")}</AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>{t("cancel")}</AlertDialogCancel>
                <AlertDialogAction variant="destructive" onClick={() => void remove()}>
                  {t("delete")}
                </AlertDialogAction>
              </AlertDialogFooter>
            </>
          )}
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
