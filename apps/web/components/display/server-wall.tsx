"use client";

import { useTranslations } from "next-intl";

import { StatusDot } from "@/components/monitors/status-dot";
import { useDuration } from "@/hooks/use-duration";
import { fitGrid } from "@/lib/screen-layout";
import { wallTiles, type Level, type Metric, type WallTile } from "@/lib/server-wall";
import { isPrivate } from "@/lib/screens";
import { cn } from "@/lib/utils";

import type { TemplateProps } from "./display-screen";
import { useNow } from "./screen-shell";
import { Sparkline } from "./sparkline";
import { useSize } from "./use-size";

// The most monitors a tile names; the rest are counted.
const MAX_MONITORS = 4;

// A server's tile is taller than a monitor's.
const TILE_ASPECT = 1.5;

// The server wall: one tile per server with its agent's status, its CPU,
// memory and disk use and its monitors, servers with a problem first. All
// of it fits on the screen. Its data is internal, so only a token display
// has it.
export function ServerWall({ screen, cpuHistory }: TemplateProps) {
  const t = useTranslations("Screen");
  // Often enough for how long a server has been away.
  const now = useNow(10_000);
  const [ref, size] = useSize<HTMLUListElement>();
  const tiles = isPrivate(screen) ? wallTiles(screen) : [];
  const grid = fitGrid(tiles.length, 0, size.width, size.height, TILE_ASPECT);

  if (tiles.length === 0) {
    return <p className="flex flex-1 items-center justify-center text-[1.6em] text-muted-foreground">{t("empty")}</p>;
  }
  return (
    <ul
      ref={ref}
      className="m-[1em] grid min-h-0 min-w-0 flex-1 gap-[0.6em]"
      style={{
        gridTemplateColumns: `repeat(${grid.columns}, minmax(0, 1fr))`,
        gridTemplateRows: `repeat(${grid.rows}, minmax(0, 1fr))`,
      }}
    >
      {tiles.map((tile) => (
        <ServerTile
          key={tile.key}
          tile={tile}
          history={screen.display.low_power ? undefined : cpuHistory.get(tile.key)}
          lowPower={screen.display.low_power}
          now={now}
        />
      ))}
    </ul>
  );
}

const TILE_TONE: Record<Level, string> = {
  red: "border-destructive bg-destructive/15",
  amber: "border-warning bg-warning/10",
  ok: "border-success/70 bg-card",
};

const BAR_TONE: Record<Level, string> = { red: "bg-destructive", amber: "bg-warning", ok: "bg-success" };
const TEXT_TONE: Record<Level, string> = { red: "text-destructive", amber: "text-warning", ok: "" };

function ServerTile({
  tile,
  history,
  lowPower,
  now,
}: {
  tile: WallTile;
  history: readonly number[] | undefined;
  lowPower: boolean;
  now: number | null;
}) {
  const t = useTranslations("Screen");
  const serverStatus = useTranslations("Agents.statuses");
  const duration = useDuration();
  const offline = tile.status === "offline";
  const level = tile.status === "pending" && tile.level === "ok" ? null : tile.level;

  return (
    <li
      className={cn(
        "screen-tile min-h-0 min-w-0 overflow-hidden rounded-[0.5em] border-l-[0.35em]",
        level ? TILE_TONE[level] : "border-muted-foreground/40 bg-card",
      )}
      data-key={tile.key}
      data-level={level ?? "pending"}
      data-status={tile.status}
    >
      <div className="wall-tile-body flex size-full flex-col justify-center gap-[0.35em] px-[0.8em] py-[0.4em]">
        <div className="flex min-w-0 items-center gap-[0.5em]">
          <StatusDot status={offline ? "down" : tile.status === "online" ? "up" : "pending"} pulse={!lowPower} className="size-[0.8em]" />
          <span className="min-w-0 flex-1 truncate text-[1.3em] leading-tight font-semibold">{tile.name}</span>
        </div>
        <p className={cn("truncate text-foreground/80", offline && "font-semibold text-destructive")}>
          {serverStatus(tile.status)}
          {offline && tile.lastSeenAt && now !== null && (
            <> · {t("lastSeen", { duration: duration(now - Date.parse(tile.lastSeenAt)) })}</>
          )}
        </p>
        {tile.cpu || tile.memory || tile.disk ? (
          <div className={cn("flex flex-col gap-[0.25em]", offline && "opacity-50")}>
            {tile.cpu && <Bar id="cpu" label={t("cpu")} metric={tile.cpu} />}
            {tile.memory && <Bar id="memory" label={t("memory")} metric={tile.memory} />}
            {tile.disk && <Bar id="disk" label={t("disk")} detail={tile.disk.mount} metric={tile.disk} />}
          </div>
        ) : (
          <p className="truncate text-muted-foreground">{t("noMetrics")}</p>
        )}
        {tile.load !== null && <p className="truncate text-destructive">{t("load", { load: tile.load.toFixed(2) })}</p>}
        {tile.swap !== null && <p className="truncate text-destructive">{t("swap", { percent: `${Math.round(tile.swap)}%` })}</p>}
        {history && history.length > 1 && (
          <Sparkline values={history} domain={[0, 100]} className="h-[1.6em] w-full shrink-0 text-muted-foreground" />
        )}
        {tile.monitors.length > 0 && (
          <ul className="flex min-w-0 flex-wrap gap-x-[0.8em] text-[0.85em]" aria-label={t("monitors")}>
            {tile.monitors.slice(0, MAX_MONITORS).map((m, i) => (
              <li key={i} className="flex max-w-full items-center gap-[0.35em]" data-monitor-status={m.status}>
                <StatusDot status={m.status} className="size-[0.6em]" />
                <span className="truncate">{m.name}</span>
              </li>
            ))}
            {tile.monitors.length > MAX_MONITORS && (
              <li className="text-muted-foreground">{t("more", { count: tile.monitors.length - MAX_MONITORS })}</li>
            )}
          </ul>
        )}
      </div>
    </li>
  );
}

// A metric as a bar with its value. The bar doesn't animate: a screen
// left on for weeks repaints only when a value changes.
function Bar({ id, label, detail, metric }: { id: string; label: string; detail?: string; metric: Metric }) {
  const percent = Math.round(metric.percent);
  return (
    <div className="flex items-center gap-[0.5em] tabular-nums" data-metric={id} data-level={metric.level}>
      <span className="w-[6.5em] shrink-0 truncate text-muted-foreground">
        {label}
        {detail && <span className="text-[0.85em]"> {detail}</span>}
      </span>
      <span className="h-[0.6em] min-w-0 flex-1 overflow-hidden rounded-full bg-foreground/15" aria-hidden>
        <span className={cn("block h-full", BAR_TONE[metric.level])} style={{ width: `${Math.min(100, Math.max(0, percent))}%` }} />
      </span>
      <span className={cn("w-[3em] shrink-0 text-right font-semibold", TEXT_TONE[metric.level])}>{percent}%</span>
    </div>
  );
}
