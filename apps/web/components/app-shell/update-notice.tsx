"use client";

import { CircleArrowUpIcon } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";

import { SidebarMenu, SidebarMenuButton, SidebarMenuItem } from "@/components/ui/sidebar";
import type { UpdateStatus } from "@/lib/updates";

// Above the account menu, for admins, while this server runs an older
// release than the latest one. Agents behind only mark the Updates entry.
export function UpdateNotice({ status }: { status: UpdateStatus | null }) {
  const t = useTranslations("Sidebar");
  if (!status?.update_available || !status.latest) return null;

  // Version tags read the same in every language.
  const versions = `${status.current} → ${status.latest.tag}`;
  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <SidebarMenuButton
          asChild
          size="lg"
          tooltip={`${t("updateAvailable")}: ${versions}`}
          className="border border-warning/40 bg-warning/10 hover:bg-warning/15 active:bg-warning/20"
        >
          <Link href="/admin/updates">
            <CircleArrowUpIcon className="text-warning" />
            <span className="flex min-w-0 flex-1 flex-col leading-tight">
              <span className="truncate font-medium text-foreground">{t("updateAvailable")}</span>
              <span className="truncate font-mono text-xs text-muted-foreground">{versions}</span>
            </span>
          </Link>
        </SidebarMenuButton>
      </SidebarMenuItem>
    </SidebarMenu>
  );
}
