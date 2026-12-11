import type { Metadata } from "next";
import { getTranslations } from "next-intl/server";

import { PageHeader } from "@/components/app-shell/page-header";

// The app shell renders this page only once the browser knows the session,
// so Next.js can't check it for instant navigation.
export const instant = false;

export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations("Monitors");
  return { title: t("title") };
}

// The monitors dashboard comes with AAL-310; until then the list is empty.
export default async function MonitorsPage() {
  const t = await getTranslations("Monitors");

  return (
    <>
      <PageHeader title={t("title")} />
      <div className="flex min-h-48 items-center justify-center border border-dashed border-input bg-card/50 px-6 py-16 text-center text-sm text-muted-foreground">
        {t("empty")}
      </div>
    </>
  );
}
