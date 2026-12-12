import type { Metadata } from "next";
import { getTranslations } from "next-intl/server";

import { AdminOnly } from "@/components/app-shell/admin-only";
import { PageHeader } from "@/components/app-shell/page-header";
import { ExportCard } from "@/components/transfer/export-card";

// The app shell renders this page only once the browser knows the session,
// so Next.js can't check it for instant navigation.
export const instant = false;

export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations("Transfer");
  return { title: t("title") };
}

// Admins only. The backend checks the role again on every call.
export default async function TransferPage() {
  const t = await getTranslations("Transfer");

  return (
    <AdminOnly>
      <PageHeader title={t("title")} description={t("description")} />
      <ExportCard />
    </AdminOnly>
  );
}
