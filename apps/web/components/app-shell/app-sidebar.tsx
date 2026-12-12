"use client";

import { ActivityIcon, ArchiveIcon, BellIcon, CpuIcon, PanelsTopLeftIcon, ServerIcon, SettingsIcon, SirenIcon, UsersIcon, WrenchIcon, type LucideIcon } from "lucide-react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { useTranslations } from "next-intl";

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
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
} from "@/components/ui/sidebar";
import type { Role } from "@/lib/auth";

import { UserMenu } from "./user-menu";

type Entry = {
  href: string;
  label: "monitors" | "servers" | "statusPages" | "incidents" | "notifications" | "maintenance" | "settings" | "users" | "agents" | "transfer";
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
  { href: "/admin/transfer", label: "transfer", icon: ArchiveIcon },
];

function isActive(pathname: string, href: string) {
  return pathname === href || pathname.startsWith(`${href}/`);
}

function EntryList({ entries }: { entries: Entry[] }) {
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
        </SidebarMenuItem>
      ))}
    </SidebarMenu>
  );
}

export function AppSidebar({ role, siteName }: { role: Role; siteName: string }) {
  const t = useTranslations("Sidebar");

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
              <EntryList entries={ADMIN_ENTRIES} />
            </SidebarGroupContent>
          </SidebarGroup>
        )}
      </SidebarContent>
      <SidebarFooter className="p-3">
        <UserMenu />
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  );
}
