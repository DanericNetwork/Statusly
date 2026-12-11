"use client";

import { useTranslations } from "next-intl";

import { Badge } from "@/components/ui/badge";
import type { Impact, IncidentStatus } from "@/lib/incidents";

const IMPACT_VARIANTS = {
  none: "outline",
  minor: "secondary",
  major: "destructive",
  critical: "destructive",
} as const;

export function ImpactBadge({ impact }: { impact: Impact }) {
  const t = useTranslations("Incidents");
  return <Badge variant={IMPACT_VARIANTS[impact]}>{t(`impact.${impact}`)}</Badge>;
}

export function StatusBadge({ status }: { status: IncidentStatus }) {
  const t = useTranslations("Incidents");
  return <Badge variant={status === "resolved" ? "outline" : "default"}>{t(`status.${status}`)}</Badge>;
}
