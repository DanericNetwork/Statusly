import { NextRequest } from "next/server";
import { getRedirectUrl, getRewrittenUrl, unstable_doesMiddlewareMatch } from "next/experimental/testing/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { config, displayApiPath, proxy, resetSetupFinished, statusPageCsp } from "./proxy";

function backend(answer: { completed: boolean } | Error) {
  const fetchMock = vi.fn(async () => {
    if (answer instanceof Error) throw answer;
    return new Response(JSON.stringify({ ...answer, token_from_env: false }), { status: 200 });
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

const page = (path: string) => new NextRequest(`http://localhost${path}`);

beforeEach(() => resetSetupFinished());
afterEach(() => vi.unstubAllGlobals());

describe("proxy", () => {
  it("sends every page to /setup while setup is open", async () => {
    backend({ completed: false });
    expect(getRedirectUrl(await proxy(page("/")))).toBe("http://localhost/setup");
    expect(getRedirectUrl(await proxy(page("/admin/settings")))).toBe("http://localhost/setup");
    expect(getRedirectUrl(await proxy(page("/setup")))).toBeNull();
  });

  it("answers 404 on /setup once setup is finished, and remembers it", async () => {
    const fetchMock = backend({ completed: true });
    expect(getRewrittenUrl(await proxy(page("/setup")))).toBe("http://localhost/_setup-finished");
    const home = await proxy(page("/"));
    expect(getRedirectUrl(home)).toBeNull();
    expect(getRewrittenUrl(home)).toBeNull();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("lets pages load while the backend can't say", async () => {
    backend(new Error("connection refused"));
    const res = await proxy(page("/"));
    expect(getRedirectUrl(res)).toBeNull();
    expect(getRewrittenUrl(res)).toBeNull();
  });

  it("answers 404 for a status page the backend doesn't publish, before rendering", async () => {
    const fetchMock = vi.fn(async (url: string) => {
      if (url.endsWith("/api/setup/status")) return new Response(JSON.stringify({ completed: true }), { status: 200 });
      // Only "acme" is published.
      return new Response(null, { status: url.endsWith("/api/public/status/acme") ? 200 : 404 });
    });
    vi.stubGlobal("fetch", fetchMock);

    const visit = (path: string) =>
      proxy(new NextRequest(`http://localhost${path}`, { headers: { "x-forwarded-for": "198.51.100.7" } }));
    expect(getRewrittenUrl(await visit("/status/draft"))).toBe("http://localhost/_status-page-not-found");
    expect(getRewrittenUrl(await visit("/status/draft/history"))).toBe("http://localhost/_status-page-not-found");
    expect(getRewrittenUrl(await visit("/status/acme/history"))).toBeNull();
    const acme = await visit("/status/acme");
    expect(getRewrittenUrl(acme)).toBeNull();
    expect(getRedirectUrl(acme)).toBeNull();
    // The backend counts the visitor, not this server, against its limit.
    expect(fetchMock).toHaveBeenLastCalledWith(
      "http://localhost:8080/api/public/status/acme",
      expect.objectContaining({ method: "HEAD", headers: { "X-Forwarded-For": "198.51.100.7" } }),
    );
  });

  it("answers 404 for a display the backend can't open, and keeps its address private", async () => {
    const fetchMock = vi.fn(async (url: string) => {
      if (url.endsWith("/api/setup/status")) return new Response(JSON.stringify({ completed: true }), { status: 200 });
      // Only the public display "lobby" and the token GOODTOKEN open.
      const opens = url.endsWith("/api/public/displays/lobby") || url.endsWith("/api/display-token/GOODTOKEN");
      return new Response(null, { status: opens ? 200 : 404 });
    });
    vi.stubGlobal("fetch", fetchMock);

    expect(getRewrittenUrl(await proxy(page("/display/noc")))).toBe("http://localhost/_display-not-found");
    expect(getRewrittenUrl(await proxy(page("/display/t/REVOKED")))).toBe("http://localhost/_display-not-found");
    for (const path of ["/display/lobby", "/display/t/GOODTOKEN"]) {
      const res = await proxy(page(path));
      expect(getRewrittenUrl(res)).toBeNull();
      // Never a sign-in redirect.
      expect(getRedirectUrl(res)).toBeNull();
      expect(res.headers.get("Referrer-Policy")).toBe("no-referrer");
      expect(res.headers.get("X-Robots-Tag")).toBe("noindex, nofollow");
    }
    expect(fetchMock).toHaveBeenLastCalledWith(
      "http://localhost:8080/api/display-token/GOODTOKEN",
      expect.objectContaining({ method: "HEAD" }),
    );
  });

  it("maps display pages to the backend's paths", () => {
    expect(displayApiPath("/display/lobby")).toBe("/api/public/displays/lobby");
    expect(displayApiPath("/display/lobby/")).toBe("/api/public/displays/lobby");
    expect(displayApiPath("/display/t/ABC")).toBe("/api/display-token/ABC");
    expect(displayApiPath("/display/t")).toBeUndefined();
    expect(displayApiPath("/display")).toBeUndefined();
    expect(displayApiPath("/display/lobby/more")).toBeUndefined();
    expect(displayApiPath("/displays")).toBeUndefined();
  });

  it("maps rotation pages to the backend's paths", () => {
    expect(displayApiPath("/rotation/office")).toBe("/api/public/rotations/office");
    expect(displayApiPath("/rotation/t/ABC/")).toBe("/api/rotation-token/ABC");
    expect(displayApiPath("/rotation/t")).toBeUndefined();
    expect(displayApiPath("/rotation")).toBeUndefined();
    expect(displayApiPath("/rotation/office/more")).toBeUndefined();
  });

  it("lets a status page load while the backend can't say", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) =>
        url.endsWith("/api/setup/status")
          ? new Response(JSON.stringify({ completed: true }), { status: 200 })
          : new Response(null, { status: 429 }),
      ),
    );
    expect(getRewrittenUrl(await proxy(page("/status/acme")))).toBeNull();
  });

  it("limits what a status page's custom CSS may load, unless the page allows external resources", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) => {
        if (url.endsWith("/api/setup/status")) return new Response(JSON.stringify({ completed: true }), { status: 200 });
        if (url.endsWith("/api/public/status/open"))
          return new Response(null, { status: 200, headers: { "X-Statusly-External-Resources": "allow" } });
        if (url.endsWith("/api/public/status/closed"))
          return new Response(null, { status: 200, headers: { "X-Statusly-External-Resources": "block" } });
        return new Response(null, { status: 503 });
      }),
    );
    const csp = async (path: string) => (await proxy(page(path))).headers.get("Content-Security-Policy");

    const strict = statusPageCsp(false);
    expect(strict).toBe("style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:");
    expect(await csp("/status/closed")).toBe(strict);
    expect(await csp("/status/closed/history")).toBe(strict);
    // While the backend can't say, the strict policy.
    expect(await csp("/status/down")).toBe(strict);

    const open = await csp("/status/open");
    expect(open).toBe(statusPageCsp(true));
    for (const directive of ["style-src", "img-src", "font-src"]) {
      expect(open).toMatch(new RegExp(`${directive} [^;]* https:(;|$)`));
    }
    // Other pages are not status pages.
    expect(await csp("/monitors")).toBeNull();
  });

  describe("share links", () => {
    // "acme" is protected with the password "open sesame"; "busy" has had
    // too many tries; "down" has no backend; "draft" isn't published.
    function unlockBackend() {
      const fetchMock = vi.fn(async (url: string, init: RequestInit = {}) => {
        if (url.endsWith("/api/setup/status")) return new Response(JSON.stringify({ completed: true }), { status: 200 });
        if (url.endsWith("/api/public/status/acme/unlock")) {
          const { password } = JSON.parse(init.body as string) as { password: string };
          if (password !== "open sesame") {
            return new Response(JSON.stringify({ error: "Wrong password.", code: "wrong_password", fields: { password: "Wrong password." } }), {
              status: 422,
            });
          }
          const headers = new Headers();
          headers.append("Set-Cookie", "statusly_status_3=ACCESS; Path=/; HttpOnly; SameSite=Lax");
          headers.append("Set-Cookie", "statusly_status_4=OTHER; Path=/; HttpOnly; SameSite=Lax");
          return new Response(null, { status: 204, headers });
        }
        if (url.endsWith("/api/public/status/busy/unlock")) return new Response(null, { status: 429, headers: { "Retry-After": "60" } });
        if (url.endsWith("/api/public/status/down/unlock")) throw new Error("connection refused");
        if (url.endsWith("/unlock")) return new Response(null, { status: 404 });
        return new Response(null, { status: 200 });
      });
      vi.stubGlobal("fetch", fetchMock);
      return fetchMock;
    }

    const visit = (path: string) =>
      proxy(new NextRequest(`http://localhost${path}`, { headers: { "x-forwarded-for": "198.51.100.7" } }));

    it("unlocks the page and drops the password from the address", async () => {
      const fetchMock = unlockBackend();
      const res = await visit("/status/acme?lang=nl&password=open%20sesame");
      expect(getRedirectUrl(res)).toBe("http://localhost/status/acme?lang=nl");
      expect(res.headers.getSetCookie()).toEqual([
        "statusly_status_3=ACCESS; Path=/; HttpOnly; SameSite=Lax",
        "statusly_status_4=OTHER; Path=/; HttpOnly; SameSite=Lax",
      ]);
      expect(res.headers.get("Referrer-Policy")).toBe("no-referrer");
      expect(fetchMock).toHaveBeenLastCalledWith(
        "http://localhost:8080/api/public/status/acme/unlock",
        expect.objectContaining({
          method: "POST",
          headers: { "X-Forwarded-For": "198.51.100.7", "Content-Type": "application/json" },
          body: JSON.stringify({ password: "open sesame" }),
        }),
      );

      // The history too, and an earlier failure is forgotten.
      const history = await visit("/status/acme/history?unlock=failed&password=open%20sesame");
      expect(getRedirectUrl(history)).toBe("http://localhost/status/acme/history");
    });

    it("sends a password that doesn't work to the lock screen, without the password", async () => {
      unlockBackend();
      for (const path of ["/status/acme?password=guess", "/status/busy?password=open%20sesame", "/status/down?password=x"]) {
        const res = await visit(path);
        const target = new URL(getRedirectUrl(res)!);
        expect(target.searchParams.get("password")).toBeNull();
        expect(target.searchParams.get("unlock")).toBe("failed");
        expect(res.headers.getSetCookie()).toEqual([]);
        expect(res.headers.get("Referrer-Policy")).toBe("no-referrer");
      }
    });

    it("answers 404 for a share link of a page the backend doesn't publish", async () => {
      unlockBackend();
      const res = await visit("/status/draft?password=open%20sesame");
      expect(getRewrittenUrl(res)).toBe("http://localhost/_status-page-not-found");
      expect(getRedirectUrl(res)).toBeNull();
    });
  });

  it("runs for pages only", () => {
    const matches = (url: string) => unstable_doesMiddlewareMatch({ config, url });
    expect(matches("/")).toBe(true);
    expect(matches("/admin/settings")).toBe(true);
    expect(matches("/setup")).toBe(true);
    expect(matches("/api/setup/status")).toBe(false);
    expect(matches("/_next/static/chunks/app.js")).toBe(false);
    expect(matches("/icons/icon-192.png")).toBe(false);
    expect(matches("/sw.js")).toBe(false);
  });
});
