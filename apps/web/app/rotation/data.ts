import { headers } from "next/headers";
import { cache } from "react";

import { BACKEND_URL, forwardedFor } from "@/lib/backend";
import { asShown, rotationUrl, type RotationScreenData, type RotationSource } from "@/lib/rotations";

// Reads a rotation's data on the server, as the screen would: no session,
// only what the rotation's access allows. Null when the rotation or the
// link doesn't exist (404). cache() reads it once per request, for both the
// metadata and the page.
export const loadRotation = cache(async (kind: RotationSource["kind"], value: string): Promise<RotationScreenData | null> => {
  const source: RotationSource = kind === "public" ? { kind, slug: value } : { kind, token: value };
  const res = await fetch(`${BACKEND_URL}${rotationUrl(source)}`, {
    headers: { Accept: "application/json", ...forwardedFor(await headers()) },
    cache: "no-store",
  });
  if (res.status === 404) return null;
  if (!res.ok) throw new Error(`rotation: HTTP ${res.status}`);
  return asShown((await res.json()) as RotationScreenData);
});
