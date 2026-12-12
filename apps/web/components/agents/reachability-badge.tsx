"use client";

import { cn } from "cn";
import { GlobeIcon } from "lucide-react";
import { useTranslations } from "next-intl";

import { Badge } from "@/components/ui/badge";
import type { Reachability } from "@/lib/agents";

const STYLE: Record<Reachability, string> = {
  checking: "text-muted-foreground",
  reachable: "border-success/30 bg-success/10 text-success",
  unreachable: "border-destructive/30 bg-destructive/10 text-destructive",
};

// What the check of an agent's host from outside says, next to the agent's
// own status: an offline agent on a reachable host stopped (or lost its
// outbound network); on an unreachable one, the server is probably down.
export function ReachabilityBadge({ reachability }: { reachability: Reachability | null }) {
  const t = useTranslations("HostCheck");
  if (!reachability) return null;
  return (
    <Badge variant="outline" className={cn(STYLE[reachability])} title={t("badgeTitle")}>
      <GlobeIcon aria-hidden />
      {t(`reachability.${reachability}`)}
    </Badge>
  );
}
