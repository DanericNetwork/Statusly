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
//
// A share link of a password-protected page (/status/<slug>?password=…)
// is unlocked here: the backend checks the password and sets its access
// cookie, which the redirect to the address without the password passes
// on. A password that doesn't work redirects with ?unlock=failed, so the
// lock screen can say so. Either way the password leaves the address
// before the page renders, and no Referer carries it.
//
// A display (/display/<slug>, or /display/t/<token> with a display token)
// answers 404 the same way when the backend can't open it: a display that
// isn't public, or a token that is unknown or revoked. So does a rotation
// (/rotation/<slug>, or /rotation/t/<token>). Its pages send no
// Referer, so a token in the address never leaves the site, and ask not to
// be indexed.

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

// Whether the backend can open the display at path (its API path, still
// URL-encoded), or undefined when it can't say. HEAD reads only the
// display, not its monitors.
async function displayOpens(apiPath: string, request: NextRequest): Promise<boolean | undefined> {
  try {
    const res = await fetch(`${BACKEND_URL}${apiPath}`, {
      method: "HEAD",
      headers: forwardedFor(request.headers),
      cache: "no-store",
      signal: AbortSignal.timeout(STATUS_TIMEOUT_MS),
    });
    if (res.status === 404) return false;
    return res.ok ? true : undefined;
  } catch {
    return undefined;
  }
}

// The backend path that opens the display or rotation page at pathname,
// or undefined when pathname is no such page. Segments stay URL-encoded.
export function displayApiPath(pathname: string): string | undefined {
  const token = /^\/display\/t\/([^/]+)\/?$/.exec(pathname)?.[1];
  if (token !== undefined) return `/api/display-token/${token}`;
  const slug = /^\/display\/([^/]+)\/?$/.exec(pathname)?.[1];
  if (slug !== undefined && slug !== "t") return `/api/public/displays/${slug}`;
  const rotationToken = /^\/rotation\/t\/([^/]+)\/?$/.exec(pathname)?.[1];
  if (rotationToken !== undefined) return `/api/rotation-token/${rotationToken}`;
  const rotation = /^\/rotation\/([^/]+)\/?$/.exec(pathname)?.[1];
  if (rotation !== undefined && rotation !== "t") return `/api/public/rotations/${rotation}`;
  return undefined;
}

async function displayProxy(apiPath: string, request: NextRequest): Promise<NextResponse> {
  const opens = await displayOpens(apiPath, request);
  const res =
    opens === false
      ? // As with /setup: no page lives at the rewritten path.
        NextResponse.rewrite(new URL("/_display-not-found", request.url))
      : NextResponse.next();
  res.headers.set("Referrer-Policy", "no-referrer");
  res.headers.set("X-Robots-Tag", "noindex, nofollow");
  return res;
}

// The backend's answer to unlocking the page at slug (still URL-encoded)
// with password, or undefined when there is none.
async function postUnlock(slug: string, password: string, request: NextRequest): Promise<Response | undefined> {
  try {
    return await fetch(`${BACKEND_URL}${publicStatusUrl(decodeURIComponent(slug))}/unlock`, {
      method: "POST",
      headers: { ...forwardedFor(request.headers), "Content-Type": "application/json" },
      body: JSON.stringify({ password }),
      cache: "no-store",
      signal: AbortSignal.timeout(STATUS_TIMEOUT_MS),
    });
  } catch {
    return undefined;
  }
}

// Unlocks the page at slug with a share link's password, and redirects to
// the same address without it.
async function unlockProxy(slug: string, password: string, request: NextRequest): Promise<NextResponse> {
  const answer = await postUnlock(slug, password, request);
  let res: NextResponse;
  if (answer?.status === 404) {
    // As with /setup: no page lives at the rewritten path.
    res = NextResponse.rewrite(new URL("/_status-page-not-found", request.url));
  } else {
    const target = request.nextUrl.clone();
    target.searchParams.delete("password");
    target.searchParams.delete("unlock");
    // 422 (a wrong password), 429 (too many tries) or no answer at all.
    if (answer?.status !== 204) target.searchParams.set("unlock", "failed");
    res = NextResponse.redirect(target);
    for (const cookie of answer?.status === 204 ? answer.headers.getSetCookie() : []) res.headers.append("Set-Cookie", cookie);
  }
  res.headers.set("Referrer-Policy", "no-referrer");
  return res;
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
  const displayPath = displayApiPath(pathname);
  if (displayPath !== undefined) return displayProxy(displayPath, request);
  const slug = /^\/status\/([^/]+)(?:\/history)?\/?$/.exec(pathname)?.[1];
  if (slug === undefined) return NextResponse.next();
  const password = request.nextUrl.searchParams.get("password");
  if (password !== null) return unlockProxy(slug, password, request);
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
