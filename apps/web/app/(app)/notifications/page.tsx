import type { Metadata } from "next";
import { getTranslations } from "next-intl/server";

import { PageHeader } from "@/components/app-shell/page-header";

import { Channels } from "./channels";

// The app shell renders this page only once the browser knows the session,
// so Next.js can't check it for instant navigation.
export const instant = false;

export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations("Channels");
  return { title: t("title") };
}

export default async function NotificationsPage() {
  const t = await getTranslations("Channels");

  return (
    <>
      <PageHeader title={t("title")} description={t("description")} />
      <Channels />
    </>
  );
}
