import type { Metadata } from "next";
import { headers } from "next/headers";
import { cache } from "react";

import { BACKEND_URL, forwardedFor } from "@/lib/backend";
import {
  accessCookies,
  PASSWORD_REQUIRED,
  publicHistoryUrl,
  publicStatusUrl,
  type LockedStatusPage,
  type PublicHistory,
  type PublishedStatusPage,
} from "@/lib/public-status";

// A password-protected page the visitor hasn't unlocked: only what its
// lock screen shows.
export type Locked = { locked: LockedStatusPage };

// Reads public data from the backend on the server, null on 404 (a draft
// or an unknown slug), or the lock screen's data on 401 for a protected
// page. This is public data only: the server never renders signed-in data.
async function readPublic<T>(path: string): Promise<T | Locked | null> {
  const incoming = await headers();
  const cookie = accessCookies(incoming.get("cookie"));
  const res = await fetch(`${BACKEND_URL}${path}`, {
    headers: { Accept: "application/json", ...forwardedFor(incoming), ...(cookie ? { Cookie: cookie } : {}) },
    cache: "no-store",
  });
  if (res.status === 404) return null;
  if (res.status === 401) {
    const body = (await res.json().catch(() => null)) as { code?: unknown; status_page?: LockedStatusPage } | null;
    if (body?.code === PASSWORD_REQUIRED && body.status_page) return { locked: body.status_page };
  }
  if (!res.ok) throw new Error(`${path}: HTTP ${res.status}`);
  return (await res.json()) as T;
}

export function isLocked(value: object): value is Locked {
  return "locked" in value;
}

// The metadata of a locked page: its title and favicon, and never indexed.
export function lockedMetadata(page: LockedStatusPage): Metadata {
  return {
    title: { absolute: page.title },
    ...(page.favicon_url ? { icons: { icon: page.favicon_url } } : {}),
    robots: { index: false, follow: false },
  };
}

// A published page read on the server, with when it was read, null for a
// draft or an unknown slug, or the lock screen's data for a protected page
// the visitor hasn't unlocked. cache() reads it once per request, for both
// the metadata and the page.
export const loadPublishedStatusPage = cache(
  async (slug: string): Promise<{ page: PublishedStatusPage; fetchedAt: string } | Locked | null> => {
    const body = await readPublic<{ status_page: PublishedStatusPage }>(publicStatusUrl(slug));
    if (!body || isLocked(body)) return body;
    return { page: body.status_page, fetchedAt: new Date().toISOString() };
  },
);

// One page (from 1) of a published page's history, null for a draft or an
// unknown slug, or the lock screen's data for a locked page.
export async function loadStatusPageHistory(slug: string, page: number): Promise<PublicHistory | Locked | null> {
  const body = await readPublic<{ history: PublicHistory }>(publicHistoryUrl(slug, page));
  if (!body || isLocked(body)) return body;
  return body.history;
}
