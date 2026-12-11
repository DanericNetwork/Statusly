import type { Metadata } from "next";
import { getTranslations } from "next-intl/server";

import { PageHeader } from "@/components/app-shell/page-header";

import { StatusPages } from "./status-pages";

// The app shell renders this page only once the browser knows the session,
// so Next.js can't check it for instant navigation.
export const instant = false;

export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations("StatusPages");
  return { title: t("title") };
}

export default async function StatusPagesPage() {
  const t = await getTranslations("StatusPages");

  return (
    <>
      <PageHeader title={t("title")} description={t("description")} />
      <StatusPages />
    </>
  );
}
