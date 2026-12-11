import { headers } from "next/headers";
import { cache } from "react";

import { BACKEND_URL, forwardedFor } from "@/lib/backend";
import { publicStatusUrl, type PublishedStatusPage } from "@/lib/public-status";

// A published page read on the server, with when it was read, or null for
// a draft or an unknown slug. This is public data only: the server never
// renders signed-in data. cache() reads it once per request, for both the
// metadata and the page.
export const loadPublishedStatusPage = cache(
  async (slug: string): Promise<{ page: PublishedStatusPage; fetchedAt: string } | null> => {
    const res = await fetch(`${BACKEND_URL}${publicStatusUrl(slug)}`, {
      headers: { Accept: "application/json", ...forwardedFor(await headers()) },
      cache: "no-store",
    });
    if (res.status === 404) return null;
    if (!res.ok) throw new Error(`status page ${slug}: HTTP ${res.status}`);
    const body = (await res.json()) as { status_page: PublishedStatusPage };
    return { page: body.status_page, fetchedAt: new Date().toISOString() };
  },
);
