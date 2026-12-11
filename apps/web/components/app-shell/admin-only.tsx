"use client";

import { useTranslations } from "next-intl";

import { useSession } from "./session-context";

// Shows its children to admins only. The backend checks the role again on
// every call, so this only spares members a page they can't use.
export function AdminOnly({ children }: { children: React.ReactNode }) {
  const t = useTranslations("AppShell");
  const { user } = useSession();

  if (user.role !== "admin") return <p className="text-muted-foreground">{t("adminOnly")}</p>;
  return children;
}
