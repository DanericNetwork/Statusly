import { headers } from "next/headers";
import { cache } from "react";

import { BACKEND_URL, forwardedFor } from "@/lib/backend";
import { publicHistoryUrl, publicStatusUrl, type PublicHistory, type PublishedStatusPage } from "@/lib/public-status";

// Reads public data from the backend on the server, or null on 404 (a
// draft or an unknown slug). This is public data only: the server never
// renders signed-in data.
async function readPublic<T>(path: string): Promise<T | null> {
  const res = await fetch(`${BACKEND_URL}${path}`, {
    headers: { Accept: "application/json", ...forwardedFor(await headers()) },
    cache: "no-store",
  });
  if (res.status === 404) return null;
  if (!res.ok) throw new Error(`${path}: HTTP ${res.status}`);
  return (await res.json()) as T;
}

// A published page read on the server, with when it was read, or null for
// a draft or an unknown slug. cache() reads it once per request, for both
// the metadata and the page.
export const loadPublishedStatusPage = cache(
  async (slug: string): Promise<{ page: PublishedStatusPage; fetchedAt: string } | null> => {
    const body = await readPublic<{ status_page: PublishedStatusPage }>(publicStatusUrl(slug));
    return body && { page: body.status_page, fetchedAt: new Date().toISOString() };
  },
);

// One page (from 1) of a published page's history, or null for a draft or
// an unknown slug.
export async function loadStatusPageHistory(slug: string, page: number): Promise<PublicHistory | null> {
  const body = await readPublic<{ history: PublicHistory }>(publicHistoryUrl(slug, page));
  return body && body.history;
}
