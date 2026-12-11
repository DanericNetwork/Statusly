"use client";

import { TriangleAlertIcon } from "lucide-react";
import { useTranslations } from "next-intl";

import { Badge } from "@/components/ui/badge";

// Marks a monitor that some of its locations see as down, but not enough
// for its confirmation rule.
export function DegradedBadge() {
  const t = useTranslations("Monitors");
  return (
    <Badge variant="outline" className="border-warning/30 bg-warning/10 text-warning">
      <TriangleAlertIcon />
      {t("status.degraded")}
    </Badge>
  );
}
