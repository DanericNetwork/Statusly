"use client";

import { ActivityIcon, SettingsIcon, UsersIcon, type LucideIcon } from "lucide-react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { useTranslations } from "next-intl";

import {
  Sidebar,
  SidebarContent,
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

type Entry = { href: string; label: "monitors" | "settings" | "users"; icon: LucideIcon };

const MEMBER_ENTRIES: Entry[] = [{ href: "/", label: "monitors", icon: ActivityIcon }];

// Shown to admins only. The backend checks the role again on every call.
const ADMIN_ENTRIES: Entry[] = [
  { href: "/admin/settings", label: "settings", icon: SettingsIcon },
  { href: "/admin/users", label: "users", icon: UsersIcon },
];

function isActive(pathname: string, href: string) {
  return href === "/" ? pathname === "/" : pathname === href || pathname.startsWith(`${href}/`);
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
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton asChild size="lg">
              <Link href="/">
                {/* eslint-disable-next-line @next/next/no-img-element -- a small static SVG */}
                <img src="/icon.svg" alt="" className="size-8 rounded-md" />
                <span className="truncate font-heading text-base font-semibold">{siteName}</span>
              </Link>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent>
        <SidebarGroup>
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
      <SidebarRail />
    </Sidebar>
  );
}
