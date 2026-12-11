"use client";

import { WrenchIcon } from "lucide-react";
import { useTranslations } from "next-intl";

import { Badge } from "@/components/ui/badge";

// Marks a monitor, or a check, that a maintenance window covers.
export function MaintenanceBadge() {
  const t = useTranslations("Maintenance");
  return (
    <Badge variant="outline" className="border-maintenance/30 bg-maintenance/10 text-maintenance">
      <WrenchIcon />
      {t("badge")}
    </Badge>
  );
}
