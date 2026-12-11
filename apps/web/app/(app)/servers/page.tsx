import type { Metadata } from "next";
import { getTranslations } from "next-intl/server";

import { PageHeader } from "@/components/app-shell/page-header";

import { Servers } from "./servers";

// The app shell renders this page only once the browser knows the session,
// so Next.js can't check it for instant navigation.
export const instant = false;

export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations("Servers");
  return { title: t("title") };
}

export default async function ServersPage() {
  const t = await getTranslations("Servers");

  return (
    <>
      <PageHeader title={t("title")} description={t("description")} />
      <Servers />
    </>
  );
}
