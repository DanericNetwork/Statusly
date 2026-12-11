import { NextRequest } from "next/server";
import { getRedirectUrl, getRewrittenUrl, unstable_doesMiddlewareMatch } from "next/experimental/testing/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { config, proxy, resetSetupFinished } from "./proxy";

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
