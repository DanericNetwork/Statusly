"use client";

import { cn } from "cn";
import { LinkIcon } from "lucide-react";
import { useTranslations } from "next-intl";

import { StatusDot } from "@/components/monitors/status-dot";
import { useScreen } from "@/hooks/use-screen";
import type { MonitorStatus } from "@/lib/monitors";
import {
  isPrivate,
  type AnyScreen,
  type PrivateScreenMonitor,
  type PrivateScreenServer,
  type PublicScreenMonitor,
  type PublicScreenServer,
  type ScreenSource,
} from "@/lib/screens";

// A wall display as a screen shows it, kept current by its stream. This is
// the plain view every template falls back to: the templates themselves
// (overview, server wall, incident focus) build on the same data.
export function DisplayScreen({ source, initial }: { source: ScreenSource; initial: AnyScreen }) {
  const { screen, gone, live } = useScreen(source, initial);
  const theme = screen.display.theme;

  return (
    <div className={cn(theme, "flex min-h-svh flex-col bg-background text-foreground")} data-theme={theme}>
      {gone ? <Gone /> : <ScreenBody screen={screen} live={live} />}
    </div>
  );
}

// The display or the link is gone. There is nothing to sign in to: the
// screen needs a new link from an admin.
function Gone() {
  const t = useTranslations("Screen");
  return (
    <main className="flex flex-1 flex-col items-center justify-center gap-3 p-8 text-center">
      <LinkIcon className="size-10 text-muted-foreground" aria-hidden />
      <h1 className="text-2xl font-semibold">{t("goneTitle")}</h1>
      <p className="max-w-md text-muted-foreground">{t("goneDescription")}</p>
    </main>
  );
}

function ScreenBody({ screen, live }: { screen: AnyScreen; live: boolean }) {
  const t = useTranslations("Screen");
  const overall = useTranslations("PublicStatus.overall");
  const details = isPrivate(screen);

  return (
    <main className="flex flex-1 flex-col gap-8 p-6 lg:p-10">
      <header className="flex flex-wrap items-baseline justify-between gap-4">
        <h1 className="text-3xl font-semibold tracking-tight">{screen.display.name}</h1>
        <div className="flex items-center gap-3 text-lg">
          <span data-overall={screen.status}>{overall(screen.status)}</span>
          <span
            className={cn("size-2 rounded-full", live ? "bg-success" : "bg-muted-foreground/50")}
            role="img"
            aria-label={live ? t("live") : t("reconnecting")}
          />
        </div>
      </header>

      {screen.groups.map((group, i) => (
        <section key={i} className="flex flex-col gap-3" aria-label={group.name || t("monitors")}>
          {group.name && <h2 className="text-lg font-medium text-muted-foreground">{group.name}</h2>}
          <ul className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
            {group.monitors.map((m) => (
              <MonitorTile key={m.key} monitor={m} details={details} />
            ))}
          </ul>
        </section>
      ))}

      {screen.servers.length > 0 && (
        <section className="flex flex-col gap-3" aria-label={t("servers")}>
          <h2 className="text-lg font-medium text-muted-foreground">{t("servers")}</h2>
          <ul className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
            {screen.servers.map((s) => (
              <ServerTile key={s.key} server={s} details={details} />
            ))}
          </ul>
        </section>
      )}
    </main>
  );
}

function MonitorTile({ monitor, details }: { monitor: PublicScreenMonitor | PrivateScreenMonitor; details: boolean }) {
  const status = useTranslations("Monitors.status");
  const m = details ? (monitor as PrivateScreenMonitor) : null;
  const problem = m && monitor.status !== "up" && m.last_message;

  return (
    <li className="flex flex-col gap-1 rounded-lg border bg-card p-4" data-key={monitor.key}>
      <div className="flex items-center gap-3">
        <StatusDot status={monitor.status} pulse />
        <span className="min-w-0 flex-1 truncate font-medium">{monitor.name}</span>
        <span className="text-sm text-muted-foreground">{status(monitor.status)}</span>
      </div>
      {m?.target && <p className="truncate font-mono text-xs text-muted-foreground">{m.target}</p>}
      {problem && <p className="line-clamp-2 text-sm text-destructive">{m.last_message}</p>}
    </li>
  );
}

const SERVER_DOT: Record<PublicScreenServer["status"], MonitorStatus> = { online: "up", offline: "down", pending: "pending" };

function ServerTile({ server, details }: { server: PublicScreenServer | PrivateScreenServer; details: boolean }) {
  const t = useTranslations("Screen");
  const status = useTranslations("Agents.statuses");
  const s = details ? (server as PrivateScreenServer) : null;
  const latest = s?.latest;

  return (
    <li className="flex flex-col gap-1 rounded-lg border bg-card p-4" data-key={server.key}>
      <div className="flex items-center gap-3">
        <StatusDot status={SERVER_DOT[server.status] ?? "pending"} pulse />
        <span className="min-w-0 flex-1 truncate font-medium">{server.name}</span>
        <span className="text-sm text-muted-foreground">{status(server.status)}</span>
      </div>
      {s?.hostname && <p className="truncate font-mono text-xs text-muted-foreground">{s.hostname}</p>}
      {latest && (
        <p className="text-sm text-muted-foreground tabular-nums">
          {t("serverUsage", {
            cpu: Math.round(latest.cpu_percent),
            memory: latest.memory_total_bytes > 0 ? Math.round((latest.memory_used_bytes / latest.memory_total_bytes) * 100) : 0,
          })}
        </p>
      )}
    </li>
  );
}
