"use client";

import { cn } from "cn";
import { ServerIcon, TriangleAlertIcon, WrenchIcon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";
import { useEffect, useRef, useState } from "react";

import { IncidentMarkdown } from "@/components/incidents/markdown";
import { StatusDot } from "@/components/monitors/status-dot";
import { IMPACT_TONES } from "@/components/public-status/impact";
import { useDuration } from "@/hooks/use-duration";
import { fitGrid, screenTiles, type Tile } from "@/lib/screen-layout";
import {
  maintenanceActive,
  type AnyScreen,
  type ScreenIncident,
  type ScreenMaintenance,
} from "@/lib/screens";

import { useNow } from "./screen-shell";
import { Sparkline } from "./sparkline";

// The overview template: every monitor and server as a colour-coded tile,
// problems first and bigger, with the open incidents and maintenance
// beside them. All of it fits on the screen.

// The most notices the side column shows; the rest are counted.
const MAX_INCIDENTS = 4;
const MAX_MAINTENANCE = 3;

export function Overview({
  screen,
  latencies,
}: {
  screen: AnyScreen;
  latencies: ReadonlyMap<number, readonly number[]>;
}) {
  const t = useTranslations("Screen");
  const lowPower = screen.display.low_power;
  // A minute is fine for when maintenance begins and ends, and for how
  // long a problem has lasted.
  const now = useNow(60_000);
  const tiles = screenTiles(screen);
  const names = new Map(
    tiles.filter((x) => x.kind === "monitor").map((x) => [x.key, x.name]),
  );
  const maintenance =
    now === null
      ? screen.maintenance
      : screen.maintenance.filter((m) => Date.parse(m.ends_at) > now);
  const notices = screen.incidents.length > 0 || maintenance.length > 0;
  const affected = new Set(screen.incidents.flatMap((i) => i.monitors));

  return (
    <div className="flex min-h-0 flex-1 gap-[1em] p-[1em]">
      {tiles.length === 0 ? (
        <p className="flex flex-1 items-center justify-center text-[1.6em] text-muted-foreground">
          {t("empty")}
        </p>
      ) : (
        <TileGrid
          tiles={tiles}
          latencies={latencies}
          lowPower={lowPower}
          affected={affected}
          now={now}
        />
      )}
      {notices && (
        <aside
          className="flex w-[30%] min-w-0 shrink-0 flex-col gap-[0.8em] overflow-hidden text-[1.15em]"
          aria-label={t("notices")}
        >
          {screen.incidents.slice(0, MAX_INCIDENTS).map((inc, i) => (
            <IncidentNotice key={`i${i}`} incident={inc} names={names} />
          ))}
          <More count={screen.incidents.length - MAX_INCIDENTS} />
          {maintenance.slice(0, MAX_MAINTENANCE).map((m, i) => (
            <MaintenanceNotice
              key={`m${i}`}
              maintenance={m}
              active={now === null ? m.active : maintenanceActive(m, now)}
              names={names}
            />
          ))}
          <More count={maintenance.length - MAX_MAINTENANCE} />
        </aside>
      )}
    </div>
  );
}

// The size of an element, kept current. One observer, gone with the
// element.
function useSize<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const [size, setSize] = useState({ width: 0, height: 0 });
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => {
      const width = el.clientWidth;
      const height = el.clientHeight;
      setSize((s) =>
        s.width === width && s.height === height ? s : { width, height },
      );
    };
    measure();
    if (typeof ResizeObserver === "undefined") {
      window.addEventListener("resize", measure);
      return () => window.removeEventListener("resize", measure);
    }
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, []);
  return [ref, size] as const;
}

function TileGrid({
  tiles,
  latencies,
  lowPower,
  affected,
  now,
}: {
  tiles: Tile[];
  latencies: ReadonlyMap<number, readonly number[]>;
  lowPower: boolean;
  affected: Set<number>;
  now: number | null;
}) {
  const [ref, size] = useSize<HTMLUListElement>();
  const problems = tiles.filter((x) => x.problem).length;
  // Problems are big only while they leave room for the rest: on a screen
  // where most things are down, every tile is the same size.
  const big =
    problems > 0 && problems <= Math.max(1, tiles.length / 3) ? problems : 0;
  const grid = fitGrid(tiles.length - big, big, size.width, size.height);

  return (
    <ul
      ref={ref}
      className="grid min-h-0 min-w-0 flex-1 gap-[0.6em]"
      style={{
        gridTemplateColumns: `repeat(${grid.columns}, minmax(0, 1fr))`,
        gridTemplateRows: `repeat(${grid.rows}, minmax(0, 1fr))`,
        gridAutoFlow: "row dense",
      }}
    >
      {tiles.map((tile) => (
        <TileView
          key={tile.id}
          tile={tile}
          big={big > 0 && tile.problem}
          latencies={
            tile.kind === "monitor" && !lowPower
              ? latencies.get(tile.key)
              : undefined
          }
          lowPower={lowPower}
          incident={tile.kind === "monitor" && affected.has(tile.key)}
          now={now}
        />
      ))}
    </ul>
  );
}

const TONE: Record<Tile["status"], string> = {
  down: "border-destructive bg-destructive/15",
  degraded: "border-warning bg-warning/15",
  maintenance: "border-maintenance bg-maintenance/10",
  pending: "border-muted-foreground/40 bg-card",
  paused: "border-muted-foreground/40 bg-card",
  up: "border-success/70 bg-card",
};

function TileView({
  tile,
  big,
  latencies,
  lowPower,
  incident,
  now,
}: {
  tile: Tile;
  big: boolean;
  latencies: readonly number[] | undefined;
  lowPower: boolean;
  incident: boolean;
  now: number | null;
}) {
  const t = useTranslations("Screen");
  const monitorStatus = useTranslations("PublicStatus.monitor");
  const serverStatus = useTranslations("Agents.statuses");
  const label =
    tile.kind === "server"
      ? serverStatus(serverOf(tile.status))
      : monitorStatus(tile.status);

  return (
    <li
      className={cn(
        "screen-tile min-h-0 min-w-0 overflow-hidden rounded-[0.5em] border-l-[0.35em]",
        TONE[tile.status],
        big && "col-span-2 row-span-2",
      )}
      data-key={tile.key}
      data-kind={tile.kind}
      data-status={tile.status}
      data-big={big || undefined}
    >
      <div className="screen-tile-body flex size-full flex-col justify-center gap-[0.25em] px-[0.8em] py-[0.4em]">
        <div className="flex min-w-0 items-center gap-[0.5em]">
          <StatusDot
            status={tile.status}
            pulse={!lowPower}
            className="size-[0.8em]"
          />
          {tile.kind === "server" && (
            <ServerIcon
              className="size-[0.9em] shrink-0 text-muted-foreground"
              aria-hidden
            />
          )}
          <span className="min-w-0 flex-1 truncate text-[1.25em] leading-tight font-semibold">
            {tile.name}
          </span>
          {incident && (
            <TriangleAlertIcon
              className="size-[1em] shrink-0 text-warning"
              role="img"
              aria-label={t("incident")}
            />
          )}
        </div>
        <p className="truncate text-[0.95em] text-foreground/80">
          {label}
          <Since tile={tile} now={now} />
        </p>
        {tile.monitor && <MonitorDetails tile={tile} latencies={latencies} />}
        {tile.server?.latest && (
          <p className="truncate text-[0.85em] text-muted-foreground tabular-nums">
            {t("serverUsage", {
              cpu: Math.round(tile.server.latest.cpu_percent),
              memory:
                tile.server.latest.memory_total_bytes > 0
                  ? Math.round(
                      (tile.server.latest.memory_used_bytes /
                        tile.server.latest.memory_total_bytes) *
                        100,
                    )
                  : 0,
            })}
          </p>
        )}
      </div>
    </li>
  );
}

function serverOf(status: Tile["status"]): "online" | "offline" | "pending" {
  return status === "up" ? "online" : status === "down" ? "offline" : "pending";
}

// How long a problem has lasted, from the monitor's status_since (token
// displays), as of the overview's minute.
function Since({ tile, now }: { tile: Tile; now: number | null }) {
  const t = useTranslations("Screen");
  const duration = useDuration();
  const since = tile.monitor?.status_since;
  if (!tile.problem || !since || now === null) return null;
  return (
    <>
      {" "}
      ·{" "}
      {t("since", { duration: duration(Math.max(0, now - Date.parse(since))) })}
    </>
  );
}

function MonitorDetails({
  tile,
  latencies,
}: {
  tile: Tile;
  latencies: readonly number[] | undefined;
}) {
  const format = useFormatter();
  const m = tile.monitor;
  if (!m) return null;
  if (tile.problem && m.last_message) {
    return (
      <p className="line-clamp-2 text-[0.85em] text-destructive">
        {m.last_message}
      </p>
    );
  }
  return (
    <div className="flex min-w-0 items-center gap-[0.6em] text-[0.85em] text-muted-foreground tabular-nums">
      {m.last_latency_ms !== null && tile.status === "up" && (
        <span>{format.number(m.last_latency_ms, { style: "unit", unit: "millisecond", unitDisplay: "short" })}</span>
      )}
      {latencies && latencies.length > 1 && (
        <Sparkline values={latencies} className="h-[1.2em] min-w-0 flex-1" />
      )}
    </div>
  );
}

function More({ count }: { count: number }) {
  const t = useTranslations("Screen");
  if (count <= 0) return null;
  return (
    <p className="text-[0.9em] text-muted-foreground">{t("more", { count })}</p>
  );
}

function affects(monitors: number[], names: Map<number, string>): string[] {
  return monitors.map((k) => names.get(k)).filter((n): n is string => !!n);
}

function IncidentNotice({
  incident,
  names,
}: {
  incident: ScreenIncident;
  names: Map<number, string>;
}) {
  const t = useTranslations("Screen");
  const tp = useTranslations("PublicStatus");
  const ti = useTranslations("Incidents");
  const format = useFormatter();
  const tone = IMPACT_TONES[incident.impact] ?? IMPACT_TONES.none;
  const monitors = affects(incident.monitors, names);
  return (
    <article
      className={cn(
        "flex flex-col gap-[0.3em] rounded-[0.5em] border border-l-[0.35em] bg-card p-[0.7em]",
        tone.border,
      )}
      data-impact={incident.impact}
    >
      <h2 className="flex items-start gap-[0.4em] text-[1.2em] leading-tight font-semibold">
        <TriangleAlertIcon
          className={cn("mt-[0.1em] size-[1em] shrink-0", tone.text)}
          aria-hidden
        />
        <span className="line-clamp-2">{incident.title}</span>
      </h2>
      <p className="text-[0.9em]">
        <span className={tone.text}>{tp(`impact.${incident.impact}`)}</span> ·{" "}
        {ti(`status.${incident.status}`)}
      </p>
      {monitors.length > 0 && (
        <p className="truncate text-[0.85em] text-muted-foreground">
          {tp("affects", {
            monitors: format.list(monitors, { type: "conjunction" }),
          })}
        </p>
      )}
      {incident.update?.message && (
        <div className="line-clamp-3 text-[0.9em] text-foreground/80">
          <IncidentMarkdown className="gap-[0.3em] text-[1em]">
            {incident.update.message}
          </IncidentMarkdown>
        </div>
      )}
      <p className="text-[0.8em] text-muted-foreground">
        {t("incidentSince", {
          time: format.dateTime(new Date(incident.started_at), {
            hour: "2-digit",
            minute: "2-digit",
            day: "numeric",
            month: "short",
          }),
        })}
      </p>
    </article>
  );
}

function MaintenanceNotice({
  maintenance,
  active,
  names,
}: {
  maintenance: ScreenMaintenance;
  active: boolean;
  names: Map<number, string>;
}) {
  const t = useTranslations("Screen");
  const tp = useTranslations("PublicStatus");
  const format = useFormatter();
  // The time alone today; with the weekday for tomorrow's.
  const clock = (iso: string) => {
    const at = new Date(iso);
    const today = at.toDateString() === new Date().toDateString();
    return format.dateTime(
      at,
      today
        ? { hour: "2-digit", minute: "2-digit" }
        : { weekday: "short", hour: "2-digit", minute: "2-digit" },
    );
  };
  const monitors = affects(maintenance.monitors, names);
  return (
    <article
      className="flex flex-col gap-[0.3em] rounded-[0.5em] border border-l-[0.35em] border-l-maintenance bg-card p-[0.7em]"
      data-active={active || undefined}
    >
      <h2 className="flex items-start gap-[0.4em] text-[1.2em] leading-tight font-semibold">
        <WrenchIcon
          className="mt-[0.1em] size-[1em] shrink-0 text-maintenance"
          aria-hidden
        />
        <span className="line-clamp-2">{maintenance.title}</span>
      </h2>
      <p className="text-[0.9em] text-maintenance">
        {active
          ? t("maintenanceUntil", { time: clock(maintenance.ends_at) })
          : t("maintenanceFrom", {
              from: clock(maintenance.starts_at),
              to: clock(maintenance.ends_at),
            })}
      </p>
      {monitors.length > 0 && (
        <p className="truncate text-[0.85em] text-muted-foreground">
          {tp("affects", {
            monitors: format.list(monitors, { type: "conjunction" }),
          })}
        </p>
      )}
    </article>
  );
}
