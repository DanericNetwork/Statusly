"use client";

import {
  ActivityIcon,
  ArchiveIcon,
  BellIcon,
  CircleArrowUpIcon,
  CpuIcon,
  PanelsTopLeftIcon,
  ServerIcon,
  SettingsIcon,
  SirenIcon,
  TvIcon,
  UsersIcon,
  WrenchIcon,
  type LucideIcon,
} from "lucide-react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { useTranslations } from "next-intl";
import { useEffect, useState } from "react";

import { Logo } from "@/components/logo";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
} from "@/components/ui/sidebar";
import type { Role } from "@/lib/auth";
import { getUpdates, needsAttention, type UpdateStatus } from "@/lib/updates";

import { UpdateNotice } from "./update-notice";
import { UserMenu } from "./user-menu";

type Entry = {
  href: string;
  label: "monitors" | "servers" | "statusPages" | "incidents" | "notifications" | "maintenance" | "settings" | "users" | "agents" | "displays" | "transfer" | "updates";
  icon: LucideIcon;
};

const MEMBER_ENTRIES: Entry[] = [
  { href: "/monitors", label: "monitors", icon: ActivityIcon },
  { href: "/servers", label: "servers", icon: CpuIcon },
  { href: "/status-pages", label: "statusPages", icon: PanelsTopLeftIcon },
  { href: "/incidents", label: "incidents", icon: SirenIcon },
  { href: "/notifications", label: "notifications", icon: BellIcon },
  { href: "/maintenance", label: "maintenance", icon: WrenchIcon },
];

// Shown to admins only. The backend checks the role again on every call.
const ADMIN_ENTRIES: Entry[] = [
  { href: "/admin/settings", label: "settings", icon: SettingsIcon },
  { href: "/admin/users", label: "users", icon: UsersIcon },
  { href: "/admin/agents", label: "agents", icon: ServerIcon },
  { href: "/admin/displays", label: "displays", icon: TvIcon },
  { href: "/admin/transfer", label: "transfer", icon: ArchiveIcon },
  { href: "/admin/updates", label: "updates", icon: CircleArrowUpIcon },
];

function isActive(pathname: string, href: string) {
  return pathname === href || pathname.startsWith(`${href}/`);
}

// flagged marks entries with something for the admin to do, such as a new
// release on Updates.
function EntryList({ entries, flagged = [] }: { entries: Entry[]; flagged?: string[] }) {
  const t = useTranslations("Sidebar");
  const pathname = usePathname();

  return (
    <SidebarMenu>
      {entries.map((entry) => (
        <SidebarMenuItem key={entry.href}>
          <SidebarMenuButton asChild isActive={isActive(pathname, entry.href)} tooltip={t(entry.label)}>
            <Link href={entry.href}>
              <entry.icon />
              <span>{t(entry.label)}</span>
            </Link>
          </SidebarMenuButton>
          {flagged.includes(entry.href) ? (
            <SidebarMenuBadge aria-label={t("needsAttention")}>
              <span className="size-2 rounded-full bg-warning" />
            </SidebarMenuBadge>
          ) : null}
        </SidebarMenuItem>
      ))}
    </SidebarMenu>
  );
}

// useUpdateStatus reads the update status for an admin, to mark Updates
// and show the update notice; null for members and until it arrives. The
// master asks GitHub at most every few hours, so reading it once per page
// load is cheap.
function useUpdateStatus(isAdmin: boolean): UpdateStatus | null {
  const [status, setStatus] = useState<UpdateStatus | null>(null);
  useEffect(() => {
    if (!isAdmin) return;
    let live = true;
    getUpdates().then(
      (s) => live && setStatus(s),
      () => {},
    );
    return () => {
      live = false;
    };
  }, [isAdmin]);
  return status;
}

export function AppSidebar({ role, siteName }: { role: Role; siteName: string }) {
  const t = useTranslations("Sidebar");
  const updates = useUpdateStatus(role === "admin");
  const updateFlag = updates !== null && needsAttention(updates);

  return (
    <Sidebar collapsible="icon">
      <SidebarHeader className="h-14 justify-center border-b border-sidebar-border">
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton asChild className="hover:bg-transparent active:bg-transparent">
              <Link href="/monitors">
                <Logo className="size-4! text-foreground" />
                <span className="truncate font-heading text-[0.9375rem] font-medium text-foreground">{siteName}</span>
              </Link>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent className="pt-2">
        <SidebarGroup>
          <SidebarGroupLabel>{t("monitoring")}</SidebarGroupLabel>
          <SidebarGroupContent>
            <EntryList entries={MEMBER_ENTRIES} />
          </SidebarGroupContent>
        </SidebarGroup>
        {role === "admin" && (
          <SidebarGroup>
            <SidebarGroupLabel>{t("admin")}</SidebarGroupLabel>
            <SidebarGroupContent>
              <EntryList entries={ADMIN_ENTRIES} flagged={updateFlag ? ["/admin/updates"] : []} />
            </SidebarGroupContent>
          </SidebarGroup>
        )}
      </SidebarContent>
      <SidebarFooter className="gap-2 p-3">
        <UpdateNotice status={updates} />
        <UserMenu />
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  );
}
