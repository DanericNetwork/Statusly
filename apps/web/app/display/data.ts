import { headers } from "next/headers";
import { cache } from "react";

import { BACKEND_URL, forwardedFor } from "@/lib/backend";
import { screenUrl, type AnyScreen, type ScreenSource } from "@/lib/screens";

// Reads a display's data on the server, as the screen would: no session,
// only what the display's access allows. Null when the display or the link
// doesn't exist (404). cache() reads it once per request, for both the
// metadata and the page.
export const loadScreen = cache(async (kind: ScreenSource["kind"], value: string): Promise<AnyScreen | null> => {
  const source: ScreenSource = kind === "public" ? { kind, slug: value } : { kind, token: value };
  const res = await fetch(`${BACKEND_URL}${screenUrl(source)}`, {
    headers: { Accept: "application/json", ...forwardedFor(await headers()) },
    cache: "no-store",
  });
  if (res.status === 404) return null;
  if (!res.ok) throw new Error(`display: HTTP ${res.status}`);
  return (await res.json()) as AnyScreen;
});
