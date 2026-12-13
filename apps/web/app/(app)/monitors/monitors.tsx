"use client";

import { ActivityIcon, MoreHorizontalIcon, PauseIcon, PencilIcon, PlayIcon, PlusIcon, SearchIcon, Trash2Icon } from "lucide-react";
import Link from "next/link";
import { useFormatter, useTranslations } from "next-intl";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";

import { DegradedBadge } from "@/components/monitors/degraded-badge";
import { MaintenanceBadge } from "@/components/monitors/maintenance-badge";
import { MonitorEditor } from "@/components/monitors/monitor-editor";
import { StatusDot } from "@/components/monitors/status-dot";
import { MONITOR_TYPES, monitorType, useTypeText } from "@/components/monitors/types";
import { UptimeBar } from "@/components/monitors/uptime-bar";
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
import { Button } from "@/components/ui/button";
import { Combobox } from "@/components/ui/combobox";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useAgentSummaries, useLocationName } from "@/hooks/use-agent-summaries";
import { useLiveEvents, type CheckResultEvent, type MonitorStateEvent } from "@/hooks/use-live-events";
import { MASTER, type AgentSummary } from "@/lib/agents";
import {
  barUptime,
  countCheck,
  deleteMonitor,
  emptyBar,
  listMonitors,
  monitorSummary,
  pauseMonitor,
  resumeMonitor,
  type LastCheck,
  type Monitor,
  type MonitorStatus,
  type UptimeHour,
} from "@/lib/monitors";

// What the dashboard shows of a monitor's checks, kept up to date by the
// live events between loads.
type Checks = { last: LastCheck | null; bar: UptimeHour[] };

type State =
  | { kind: "loading" }
  | { kind: "failed" }
  | { kind: "ready"; monitors: Monitor[]; checks: Record<number, Checks> };

const STATUSES: readonly MonitorStatus[] = ["up", "down", "degraded", "pending", "maintenance", "paused"];
const ALL = "";
const ALL_ITEM = "*";

// The newer of two checks. A load that started before a live event may
// answer after it; the event's check is the newer one then.
function newer(a: LastCheck | null, b: LastCheck | null): LastCheck | null {
  if (!a || !b) return a ?? b;
  return Date.parse(a.checked_at) >= Date.parse(b.checked_at) ? a : b;
}

// The dashboard: every monitor with its status, last latency and the last
// 24 hours, grouped by tag. Check results and status changes arrive live.
export function Monitors() {
  const t = useTranslations("Monitors");
  const tc = useTranslations("Combobox");
  const typeText = useTypeText();
  const [state, setState] = useState<State>({ kind: "loading" });
  const [query, setQuery] = useState("");
  const [status, setStatus] = useState<MonitorStatus | typeof ALL>(ALL);
  const [tag, setTag] = useState(ALL);
  const [type, setType] = useState(ALL);
  const [editing, setEditing] = useState<{ monitor: Monitor | null } | null>(null);
  const [editorOpen, setEditorOpen] = useState(false);
  // The monitor asked about stays while the dialog animates out.
  const [deleting, setDeleting] = useState<Monitor | null>(null);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const loading = useRef(false);
  const agents = useAgentSummaries();

  const load = useCallback(() => {
    loading.current = true;
    Promise.all([listMonitors(), monitorSummary()]).then(
      ([monitors, summary]) => {
        loading.current = false;
        setState((s) => {
          const before = s.kind === "ready" ? s.checks : {};
          const checks: Record<number, Checks> = {};
          for (const m of summary) {
            checks[m.id] = { last: newer(m.last_check, before[m.id]?.last ?? null), bar: m.uptime_bar };
          }
          return { kind: "ready", monitors, checks };
        });
      },
      () => {
        loading.current = false;
        setState((s) => (s.kind === "ready" ? s : { kind: "failed" }));
      },
    );
  }, []);

  useEffect(load, [load]);

  // An event for a monitor this page doesn't know, such as one added in
  // another tab, means the list is out of date.
  const reloadUnknown = (id: number) => {
    if (state.kind === "ready" && !state.monitors.some((m) => m.id === id) && !loading.current) load();
  };

  useLiveEvents({
    // Events sent while the stream was down are lost, so read everything again.
    onOpen: load,
    check_result: (e: CheckResultEvent) => {
      reloadUnknown(e.monitor_id);
      setState((s) => {
        if (s.kind !== "ready" || !s.monitors.some((m) => m.id === e.monitor_id)) return s;
        const was = s.checks[e.monitor_id] ?? { last: null, bar: emptyBar() };
        const last: LastCheck = { checked_at: e.checked_at, status: e.status, latency_ms: e.latency_ms, message: e.message };
        return {
          ...s,
          checks: {
            ...s.checks,
            // A check during maintenance doesn't count toward uptime. Uptime
            // follows the monitor's own status, not this location's.
            [e.monitor_id]: {
              last: newer(was.last, last),
              bar: e.maintenance ? was.bar : countCheck(was.bar, e.checked_at, !e.monitor_down),
            },
          },
        };
      });
    },
    monitor_state: (e: MonitorStateEvent) => {
      reloadUnknown(e.monitor_id);
      setState((s) => {
        if (s.kind !== "ready") return s;
        const monitors = s.monitors.map((m) =>
          m.id === e.monitor_id && STATUSES.includes(e.to as MonitorStatus)
            ? { ...m, status: e.to as MonitorStatus, status_since: e.at, paused: e.to === "paused" }
            : m,
        );
        return { ...s, monitors };
      });
    },
  });

  // Puts a changed or new monitor in the list, kept in name order.
  function put(monitor: Monitor) {
    setState((s) => {
      if (s.kind !== "ready") return s;
      const others = s.monitors.filter((m) => m.id !== monitor.id);
      const monitors = [...others, monitor].sort((a, b) => a.name.localeCompare(b.name) || a.id - b.id);
      const checks = s.checks[monitor.id] ? s.checks : { ...s.checks, [monitor.id]: { last: null, bar: emptyBar() } };
      return { ...s, monitors, checks };
    });
  }

  function openEditor(monitor: Monitor | null) {
    setEditing({ monitor });
    setEditorOpen(true);
  }

  async function togglePause(monitor: Monitor) {
    try {
      const changed = monitor.paused ? await resumeMonitor(monitor.id) : await pauseMonitor(monitor.id);
      put(changed);
      toast.success(t(changed.paused ? "pausedToast" : "resumedToast", { name: changed.name }));
    } catch {
      toast.error(t("failed"));
    }
  }

  async function remove(monitor: Monitor) {
    try {
      await deleteMonitor(monitor.id);
      setState((s) => (s.kind === "ready" ? { ...s, monitors: s.monitors.filter((m) => m.id !== monitor.id) } : s));
      toast.success(t("deletedToast", { name: monitor.name }));
    } catch {
      toast.error(t("failed"));
    }
  }

  const monitors = useMemo(() => (state.kind === "ready" ? state.monitors : []), [state]);
  const knownTags = useMemo(() => [...new Set(monitors.flatMap((m) => m.tags))].sort((a, b) => a.localeCompare(b)), [monitors]);
  const knownTypes = useMemo(
    () => [...new Set([...MONITOR_TYPES.map((d) => d.type), ...monitors.map((m) => m.type)])],
    [monitors],
  );

  if (state.kind === "loading") {
    return (
      <div className="flex flex-col gap-4" aria-busy>
        <Skeleton className="h-9 w-full" />
        <Skeleton className="h-64 w-full" />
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

  const editor = (
    <MonitorEditor
      open={editorOpen}
      onOpenChange={setEditorOpen}
      monitor={editing?.monitor ?? null}
      knownTags={knownTags}
      onSaved={(monitor, created) => {
        put(monitor);
        // A new push monitor stays open, now as stored, to show its push URL.
        if (created && monitorType(monitor.type)?.pushed) setEditing({ monitor });
        else setEditorOpen(false);
      }}
      onChanged={(monitor) => {
        put(monitor);
        setEditing({ monitor });
      }}
    />
  );

  if (monitors.length === 0) {
    return (
      <>
        <Empty className="border border-dashed border-input bg-card/50 py-16">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ActivityIcon />
            </EmptyMedia>
            <EmptyTitle>{t("empty")}</EmptyTitle>
            <EmptyDescription>{t("emptyDescription")}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button onClick={() => openEditor(null)}>
              <PlusIcon />
              {t("add")}
            </Button>
          </EmptyContent>
        </Empty>
        {editor}
      </>
    );
  }

  const counts = Object.fromEntries(STATUSES.map((s) => [s, monitors.filter((m) => m.status === s).length])) as Record<
    MonitorStatus,
    number
  >;
  const needle = query.trim().toLowerCase();
  const shown = monitors.filter(
    (m) =>
      (status === ALL || m.status === status) &&
      (tag === ALL || m.tags.includes(tag)) &&
      (type === ALL || m.type === type) &&
      (needle === "" ||
        m.name.toLowerCase().includes(needle) ||
        (monitorType(m.type)?.target(m.config) ?? "").toLowerCase().includes(needle) ||
        m.tags.some((x) => x.toLowerCase().includes(needle))),
  );

  // One group per tag, a monitor in each of its tags, then the untagged
  // ones. Without any tags it is one list without a heading.
  const groups: { name: string | null; monitors: Monitor[] }[] = [];
  for (const name of tag === ALL ? knownTags : [tag]) {
    const inTag = shown.filter((m) => m.tags.includes(name));
    if (inTag.length > 0) groups.push({ name, monitors: inTag });
  }
  const untagged = shown.filter((m) => m.tags.length === 0);
  if (untagged.length > 0) groups.push({ name: knownTags.length > 0 ? t("untagged") : null, monitors: untagged });

  const filtered = needle !== "" || status !== ALL || tag !== ALL || type !== ALL;

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-3 md:flex-row md:items-center">
        <div className="relative md:max-w-xs md:flex-1">
          <SearchIcon className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t("search")}
            aria-label={t("search")}
            className="pl-9"
          />
        </div>
        <div className="grid grid-cols-2 gap-3 md:flex">
          <Combobox
            className="w-full md:w-40"
            value={tag}
            onValueChange={setTag}
            options={[{ value: ALL, label: t("allTags") }, ...knownTags.map((x) => ({ value: x, label: x }))]}
            searchPlaceholder={tc("search")}
            emptyText={tc("empty")}
            aria-label={t("tagFilter")}
          />
          {/* A select item can't have the empty value, so "all" gets its own. */}
          <Select value={type === ALL ? ALL_ITEM : type} onValueChange={(v) => setType(v === ALL_ITEM ? ALL : v)}>
            <SelectTrigger className="w-full md:w-40" aria-label={t("typeFilter")}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={ALL_ITEM}>{t("allTypes")}</SelectItem>
              {knownTypes.map((x) => (
                <SelectItem key={x} value={x}>
                  {typeText.name(x)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        <Button className="md:ml-auto" onClick={() => openEditor(null)}>
          <PlusIcon />
          {t("add")}
        </Button>
      </div>

      <div className="flex flex-wrap gap-2" role="group" aria-label={t("statusFilter")}>
        <StatusChip active={status === ALL} onClick={() => setStatus(ALL)} label={t("all")} count={monitors.length} />
        {STATUSES.map((s) => (
          <StatusChip
            key={s}
            status={s}
            active={status === s}
            onClick={() => setStatus(status === s ? ALL : s)}
            label={t(`status.${s}`)}
            count={counts[s]}
          />
        ))}
      </div>

      {groups.length === 0 ? (
        <div className="flex flex-col items-center gap-3 border border-dashed border-input bg-card/50 px-6 py-12 text-center text-sm text-muted-foreground">
          {t("noMatch")}
          {filtered && (
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                setQuery("");
                setStatus(ALL);
                setTag(ALL);
                setType(ALL);
              }}
            >
              {t("clearFilters")}
            </Button>
          )}
        </div>
      ) : (
        groups.map((group) => (
          <section key={group.name ?? ""} className="flex flex-col gap-2" aria-label={group.name ?? t("title")}>
            {group.name !== null && <h2 className="label-caps text-muted-foreground">{group.name}</h2>}
            <MonitorTable
              monitors={group.monitors}
              checks={state.checks}
              agents={agents}
              onEdit={openEditor}
              onTogglePause={(m) => void togglePause(m)}
              onDelete={(m) => {
                setDeleting(m);
                setConfirmOpen(true);
              }}
            />
          </section>
        ))
      )}

      {editor}

      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent>
          {deleting && (
            <>
              <AlertDialogHeader>
                <AlertDialogTitle>{t("deleteTitle", { name: deleting.name })}</AlertDialogTitle>
                <AlertDialogDescription>{t("deleteDescription")}</AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>{t("cancel")}</AlertDialogCancel>
                <AlertDialogAction variant="destructive" onClick={() => void remove(deleting)}>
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

function StatusChip({
  status,
  active,
  onClick,
  label,
  count,
}: {
  status?: MonitorStatus;
  active: boolean;
  onClick: () => void;
  label: string;
  count: number;
}) {
  return (
    <Button variant={active ? "secondary" : "ghost"} size="sm" aria-pressed={active} onClick={onClick} className="gap-2">
      {status && <StatusDot status={status} />}
      {label}
      <span className="font-mono text-xs text-muted-foreground tabular-nums">{count}</span>
    </Button>
  );
}

type TableProps = {
  monitors: Monitor[];
  checks: Record<number, Checks>;
  // To name the agents monitors run from; null while they aren't known.
  agents: readonly AgentSummary[] | null;
  onEdit: (monitor: Monitor) => void;
  onTogglePause: (monitor: Monitor) => void;
  onDelete: (monitor: Monitor) => void;
};

function MonitorTable({ monitors, checks, agents, onEdit, onTogglePause, onDelete }: TableProps) {
  const t = useTranslations("Monitors");
  const tm = useTranslations("Monitor");
  const format = useFormatter();
  const typeText = useTypeText();
  const locationName = useLocationName(agents);

  return (
    <div className="border bg-card shadow-node">
      <Table className="table-fixed">
        <TableHeader>
          <TableRow>
            <TableHead>{t("name")}</TableHead>
            <TableHead className="hidden w-28 lg:table-cell">{t("type")}</TableHead>
            <TableHead className="w-24 text-right">{t("latency")}</TableHead>
            <TableHead className="hidden w-56 md:table-cell">{t("uptime")}</TableHead>
            <TableHead className="w-12">
              <span className="sr-only">{t("actions")}</span>
            </TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {monitors.map((monitor) => {
            const c = checks[monitor.id] ?? { last: null, bar: emptyBar() };
            const def = monitorType(monitor.type);
            const target = def?.target(monitor.config) ?? "";
            const uptime = barUptime(c.bar);
            return (
              <TableRow key={monitor.id} className={monitor.paused ? "text-muted-foreground" : undefined}>
                <TableCell>
                  <div className="flex min-w-0 items-center gap-3">
                    <StatusDot status={monitor.status} label={t(`status.${monitor.status}`)} pulse />
                    <div className="flex min-w-0 flex-col">
                      <span className="flex min-w-0 items-center gap-2">
                        <Link href={`/monitors/${monitor.id}`} className="truncate font-medium hover:underline">
                          {monitor.name}
                        </Link>
                        {monitor.status === "maintenance" && <MaintenanceBadge />}
                        {monitor.status === "degraded" && <DegradedBadge />}
                      </span>
                      {target && <span className="truncate font-mono text-xs text-muted-foreground">{target}</span>}
                      {(monitor.locations.length > 1 || monitor.locations[0] !== MASTER) && (
                        <span className="truncate text-xs text-muted-foreground">
                          {tm("runsFrom", { locations: format.list(monitor.locations.map(locationName)) })}
                        </span>
                      )}
                    </div>
                  </div>
                </TableCell>
                <TableCell className="hidden text-muted-foreground lg:table-cell">
                  <span className="flex items-center gap-2">
                    {def && <def.icon className="size-3.5" />}
                    {typeText.name(monitor.type)}
                  </span>
                </TableCell>
                <TableCell
                  className="text-right font-mono text-xs tabular-nums"
                  title={c.last ? format.dateTime(new Date(c.last.checked_at), { dateStyle: "medium", timeStyle: "medium" }) : undefined}
                >
                  {c.last?.latency_ms != null ? (
                    format.number(c.last.latency_ms, { style: "unit", unit: "millisecond", unitDisplay: "short" })
                  ) : (
                    <span className="text-muted-foreground">—</span>
                  )}
                </TableCell>
                <TableCell className="hidden md:table-cell">
                  <div className="flex items-center gap-3">
                    <UptimeBar hours={c.bar} uptime={uptime} className="flex-1" />
                    <span className="w-14 text-right font-mono text-xs text-muted-foreground tabular-nums">
                      {uptime === null ? "—" : format.number(uptime / 100, { style: "percent", maximumFractionDigits: 1 })}
                    </span>
                  </div>
                </TableCell>
                <TableCell className="text-right">
                  <MonitorActions
                    monitor={monitor}
                    onEdit={() => onEdit(monitor)}
                    onTogglePause={() => onTogglePause(monitor)}
                    onDelete={() => onDelete(monitor)}
                  />
                </TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </Table>
    </div>
  );
}

type ActionsProps = { monitor: Monitor; onEdit: () => void; onTogglePause: () => void; onDelete: () => void };

function MonitorActions({ monitor, onEdit, onTogglePause, onDelete }: ActionsProps) {
  const t = useTranslations("Monitors");

  // Not modal, so the sheet or dialog an item opens gets the focus and the
  // pointer back when the menu closes.
  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon-sm" aria-label={t("actionsFor", { name: monitor.name })}>
          <MoreHorizontalIcon />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="min-w-44">
        <DropdownMenuItem onSelect={onEdit} disabled={!monitorType(monitor.type)}>
          <PencilIcon />
          {t("edit")}
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={onTogglePause}>
          {monitor.paused ? <PlayIcon /> : <PauseIcon />}
          {monitor.paused ? t("resume") : t("pause")}
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem variant="destructive" onSelect={onDelete}>
          <Trash2Icon />
          {t("delete")}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
