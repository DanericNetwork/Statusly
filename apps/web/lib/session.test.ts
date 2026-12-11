import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { change, resetCsrfToken, SIGNED_OUT_EVENT } from "./session";

type Answer = { status: number; body: unknown };

// Answers fetch calls in order and records the CSRF header of every write.
function mockFetch(...answers: Answer[]) {
  const fetchMock = vi.fn(async () => {
    const next = answers.shift();
    if (!next) throw new Error("unexpected fetch");
    return new Response(JSON.stringify(next.body), { status: next.status });
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

function calls(fetchMock: ReturnType<typeof mockFetch>) {
  return fetchMock.mock.calls.map((call) => {
    const [url, init] = call as unknown as [string, RequestInit];
    return `${init.method} ${url} ${(init.headers as Record<string, string>)["X-CSRF-Token"] ?? "-"}`;
  });
}

beforeEach(() => resetCsrfToken());
afterEach(() => vi.unstubAllGlobals());

describe("change", () => {
  it("fetches the token once and sends it with every write", async () => {
    const fetchMock = mockFetch(
      { status: 200, body: { csrf_token: "t1" } },
      { status: 200, body: { ok: 1 } },
      { status: 200, body: { ok: 2 } },
    );

    await expect(change("POST", "/api/a", { x: 1 })).resolves.toEqual({ ok: 1 });
    await change("DELETE", "/api/b");
    expect(calls(fetchMock)).toEqual(["GET /api/auth/csrf -", "POST /api/a t1", "DELETE /api/b t1"]);
  });

  it("fetches a new token and retries once after a CSRF 403", async () => {
    const fetchMock = mockFetch(
      { status: 200, body: { csrf_token: "old" } },
      { status: 403, body: { error: "bad token", code: "csrf_invalid" } },
      { status: 200, body: { csrf_token: "new" } },
      { status: 200, body: { ok: true } },
    );

    await expect(change("POST", "/api/a")).resolves.toEqual({ ok: true });
    expect(calls(fetchMock)).toEqual(["GET /api/auth/csrf -", "POST /api/a old", "GET /api/auth/csrf -", "POST /api/a new"]);
  });

  it("gives up after the second CSRF 403", async () => {
    mockFetch(
      { status: 200, body: { csrf_token: "a" } },
      { status: 403, body: { error: "bad token", code: "csrf_invalid" } },
      { status: 200, body: { csrf_token: "b" } },
      { status: 403, body: { error: "bad token", code: "csrf_invalid" } },
    );

    await expect(change("POST", "/api/a")).rejects.toMatchObject({ status: 403 });
  });

  it("does not retry other errors", async () => {
    const fetchMock = mockFetch(
      { status: 200, body: { csrf_token: "a" } },
      { status: 403, body: { error: "Only admins can do this.", code: "admin_only" } },
    );

    await expect(change("POST", "/api/a")).rejects.toMatchObject({ status: 403 });
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("swaps in the token from an answer", async () => {
    const fetchMock = mockFetch(
      { status: 200, body: { csrf_token: "before" } },
      { status: 200, body: { user: {}, csrf_token: "after" } },
      { status: 200, body: {} },
    );

    await change("POST", "/api/auth/login", {});
    await change("POST", "/api/a");
    expect(calls(fetchMock).at(-1)).toBe("POST /api/a after");
  });

  it("announces a 401: the session ended", async () => {
    mockFetch(
      { status: 200, body: { csrf_token: "a" } },
      { status: 401, body: { error: "You are not signed in.", code: "unauthenticated" } },
    );
    const listener = vi.fn();
    window.addEventListener(SIGNED_OUT_EVENT, listener);

    await expect(change("POST", "/api/a")).rejects.toMatchObject({ status: 401 });
    expect(listener).toHaveBeenCalledOnce();
    window.removeEventListener(SIGNED_OUT_EVENT, listener);
  });
});
