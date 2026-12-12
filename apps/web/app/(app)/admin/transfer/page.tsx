import type { Metadata } from "next";
import { getTranslations } from "next-intl/server";

import { AdminOnly } from "@/components/app-shell/admin-only";
import { PageHeader } from "@/components/app-shell/page-header";
import { ConfigFileCard } from "@/components/transfer/config-file-card";
import { ExportCard } from "@/components/transfer/export-card";
import { KumaImportCard } from "@/components/transfer/kuma-import-card";
import { MoveCard } from "@/components/transfer/move-card";
import { ScheduledExportsCard } from "@/components/transfer/scheduled-exports-card";
import { TransferCodeCard } from "@/components/transfer/transfer-code-card";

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
      <div className="flex flex-col gap-6">
        <TransferCodeCard />
        <MoveCard />
        <ExportCard />
        <ScheduledExportsCard />
        <ConfigFileCard />
        <KumaImportCard />
      </div>
    </AdminOnly>
  );
}
