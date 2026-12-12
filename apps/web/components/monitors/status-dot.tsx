import { cn } from "cn";

import type { MonitorStatus } from "@/lib/monitors";

const COLORS: Record<MonitorStatus, string> = {
  up: "bg-success",
  down: "bg-destructive",
  degraded: "bg-warning",
  pending: "bg-warning",
  paused: "bg-muted-foreground/50",
  maintenance: "bg-maintenance",
};

// A monitor's status as a coloured dot. With `pulse`, a down dot pulses,
// for a monitor that is down right now rather than a legend. The dot is
// decorative: show the status as text next to it, or give it a label.
export function StatusDot({
  status,
  label,
  pulse = false,
  className,
}: {
  status: MonitorStatus;
  label?: string;
  pulse?: boolean;
  className?: string;
}) {
  return (
    <span
      className={cn("relative inline-flex size-2.5 shrink-0", className)}
      role={label ? "img" : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      data-status={status}
    >
      {pulse && status === "down" && (
        <span className="absolute inset-0 animate-ping rounded-full bg-destructive opacity-60 motion-reduce:hidden" />
      )}
      <span className={cn("relative inline-flex size-full rounded-full", COLORS[status])} />
    </span>
  );
}
