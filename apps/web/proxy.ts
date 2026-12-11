import { NextResponse, type NextRequest } from "next/server";

// Until setup is finished every page redirects to /setup; afterwards /setup
// answers 404. The backend's GET /api/setup/status says which. Setup never
// opens again once finished, so a finished answer is kept.

const BACKEND_URL = process.env.BACKEND_URL ?? "http://localhost:8080";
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
  // undefined: the backend is down or starting. Let the page load; its API
  // calls get the backend's own answer.
  return NextResponse.next();
}

export const config = {
  // Pages only: not the API (Caddy sends it to the backend anyway), Next.js
  // assets, icons, metadata files or the service worker.
  matcher: [
    "/((?!api/|_next/static|_next/image|icons/|favicon.ico|icon.svg|manifest.webmanifest|robots.txt|sitemap.xml|sw.js).*)",
  ],
};
