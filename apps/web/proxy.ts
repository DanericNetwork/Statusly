import { NextResponse, type NextRequest } from "next/server";

import { BACKEND_URL, forwardedFor } from "@/lib/backend";
import { publicStatusUrl } from "@/lib/public-status";

// Until setup is finished every page redirects to /setup; afterwards /setup
// answers 404. The backend's GET /api/setup/status says which. Setup never
// opens again once finished, so a finished answer is kept.
//
// A public status page (/status/<slug>, and its /history) answers 404 when
// the backend has no published page there. The page streams, and a stream
// has sent its 200 before the page knows, so the check happens here,
// before rendering.
//
// A public status page also gets its Content-Security-Policy here, as it
// depends on the page: see statusPageCsp.

const STATUS_TIMEOUT_MS = 2000;

let finished = false;

// Whether setup is finished, or undefined when the backend can't say.
export async function setupFinished(): Promise<boolean | undefined> {
  if (finished) return true;
  try {
    const res = await fetch(`${BACKEND_URL}/api/setup/status`, {
      cache: "no-store",
      signal: AbortSignal.timeout(STATUS_TIMEOUT_MS),
    });
    if (!res.ok) return undefined;
    const body = (await res.json()) as { completed?: unknown };
    finished = body.completed === true;
    return finished;
  } catch {
    return undefined;
  }
}

// Forgets a finished answer. For tests.
export function resetSetupFinished() {
  finished = false;
}

function isSetupPath(pathname: string) {
  return pathname === "/setup" || pathname.startsWith("/setup/");
}

// The Content-Security-Policy of a public status page. Its custom CSS may
// load stylesheets, images and fonts from this site only, so it can't pull
// in trackers or fonts from elsewhere; with the page's "allow external
// images and fonts" on, also from any https: address. Inline styles stay
// allowed for the page's own style attributes: they can't load anything
// the other directives don't allow. Scripts are not this policy's concern.
export function statusPageCsp(allowExternal: boolean): string {
  const extra = allowExternal ? " https:" : "";
  return [
    `style-src 'self' 'unsafe-inline'${extra}`,
    `img-src 'self' data: blob:${extra}`,
    `font-src 'self' data:${extra}`,
  ].join("; ");
}

type PublishedAnswer = { published: boolean | undefined; allowExternal: boolean };

// Whether the backend has a published page at slug (still URL-encoded), or
// undefined when it can't say, and whether its custom CSS may load external
// resources. HEAD reads only the page, not its monitors.
async function statusPagePublished(slug: string, request: NextRequest): Promise<PublishedAnswer> {
  const unknown = { published: undefined, allowExternal: false };
  try {
    const res = await fetch(`${BACKEND_URL}${publicStatusUrl(decodeURIComponent(slug))}`, {
      method: "HEAD",
      headers: forwardedFor(request.headers),
      cache: "no-store",
      signal: AbortSignal.timeout(STATUS_TIMEOUT_MS),
    });
    if (res.status === 404) return { published: false, allowExternal: false };
    if (!res.ok) return unknown;
    return { published: true, allowExternal: res.headers.get("X-Statusly-External-Resources") === "allow" };
  } catch {
    return unknown;
  }
}

export async function proxy(request: NextRequest) {
  const done = await setupFinished();
  const { pathname } = request.nextUrl;

  if (done === true && isSetupPath(pathname)) {
    // No page lives here, so Next.js renders its 404.
    return NextResponse.rewrite(new URL("/_setup-finished", request.url));
  }
  if (done === false && !isSetupPath(pathname)) {
    return NextResponse.redirect(new URL("/setup", request.url));
  }
  const slug = /^\/status\/([^/]+)(?:\/history)?\/?$/.exec(pathname)?.[1];
  if (slug === undefined) return NextResponse.next();
  const { published, allowExternal } = await statusPagePublished(slug, request);
  if (published === false) {
    // As with /setup: no page lives at the rewritten path.
    return NextResponse.rewrite(new URL("/_status-page-not-found", request.url));
  }
  // undefined: the backend is down or starting. Let the page load, with the
  // strict policy; its API calls get the backend's own answer.
  const res = NextResponse.next();
  res.headers.set("Content-Security-Policy", statusPageCsp(allowExternal));
  return res;
}

export const config = {
  // Pages only: not the API (Caddy sends it to the backend anyway), Next.js
  // assets, icons, metadata files or the service worker.
  matcher: [
    "/((?!api/|_next/static|_next/image|icons/|favicon.ico|icon.svg|manifest.webmanifest|robots.txt|sitemap.xml|sw.js).*)",
  ],
};
