import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { getTranslations } from "next-intl/server";

import { loadPublishedStatusPage, loadStatusPageHistory } from "../data";
import { StatusHistory } from "./history";

// The page waits for the backend, so navigating to it can't be instant.
export const instant = false;

export async function generateMetadata({ params }: PageProps<"/status/[slug]/history">): Promise<Metadata> {
  const loaded = await loadPublishedStatusPage((await params).slug);
  if (!loaded) notFound();
  const { page } = loaded;
  const t = await getTranslations("PublicStatus");
  return {
    title: { absolute: t("historyMetaTitle", { title: page.title }) },
    description: t("historyDescription"),
    ...(page.favicon_url ? { icons: { icon: page.favicon_url } } : {}),
    ...(page.noindex ? { robots: { index: false, follow: false } } : {}),
  };
}

// ?page= as a page number from 1, or null when it isn't one. Without it,
// the first page.
function pageNumber(value: string | string[] | undefined): number | null {
  if (value === undefined) return 1;
  if (typeof value !== "string" || !/^[1-9][0-9]{0,5}$/.test(value)) return null;
  return Number(value);
}

// The history of a public status page: resolved incidents and finished
// maintenance of the last 90 days, a page at a time. Like the status page
// it needs no session; proxy.ts answers 404 for a draft or an unknown slug.
export default async function StatusHistoryPage({ params, searchParams }: PageProps<"/status/[slug]/history">) {
  const { slug } = await params;
  const number = pageNumber((await searchParams).page);
  if (number === null) notFound();
  const [loaded, history] = await Promise.all([loadPublishedStatusPage(slug), loadStatusPageHistory(slug, number)]);
  if (!loaded || !history) notFound();
  return <StatusHistory slug={slug} page={loaded.page} history={history} />;
}
