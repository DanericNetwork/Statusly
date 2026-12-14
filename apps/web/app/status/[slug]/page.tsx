import type { Metadata } from "next";
import { notFound } from "next/navigation";
import { getTranslations } from "next-intl/server";

import { isLocked, loadPublishedStatusPage, lockedMetadata } from "./data";
import { LockScreen } from "./lock-screen";
import { PublicStatus } from "./public-status";

// The page waits for the backend, so navigating to it can't be instant.
export const instant = false;

export async function generateMetadata({ params }: PageProps<"/status/[slug]">): Promise<Metadata> {
  const loaded = await loadPublishedStatusPage((await params).slug);
  if (!loaded) notFound();
  if (isLocked(loaded)) return lockedMetadata(loaded.locked);
  const { page } = loaded;
  const t = await getTranslations("PublicStatus");
  return {
    title: { absolute: page.title },
    description: page.description || t("metaDescription", { title: page.title }),
    ...(page.favicon_url ? { icons: { icon: page.favicon_url } } : {}),
    ...(page.noindex ? { robots: { index: false, follow: false } } : {}),
  };
}

// A public status page, signed in or not. The server renders it from the
// backend's public data; the browser then refreshes it. proxy.ts answers
// 404 for a draft or an unknown slug before this renders; notFound() here
// covers a page unpublished in between. A password-protected page the
// visitor hasn't unlocked shows its lock screen instead.
export default async function PublicStatusPage({ params, searchParams }: PageProps<"/status/[slug]">) {
  const { slug } = await params;
  const loaded = await loadPublishedStatusPage(slug);
  if (!loaded) notFound();
  if (isLocked(loaded)) return <LockScreen slug={slug} page={loaded.locked} linkFailed={(await searchParams).unlock === "failed"} />;
  return <PublicStatus slug={slug} initial={loaded.page} fetchedAt={loaded.fetchedAt} />;
}
